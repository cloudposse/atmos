package schema

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sync/singleflight"

	"github.com/cloudposse/atmos/pkg/config/casemap"
	"github.com/cloudposse/atmos/pkg/profiler"
	"github.com/cloudposse/atmos/pkg/store"
)

type AtmosSectionMapType = map[string]any

// DeferredEvaluationContext holds invocation-local evaluated values, independently
// of the authentication implementation. The resolver identifies the invocation.
type DeferredEvaluationContext struct {
	Manager        any
	Values         sync.Map
	StoreValues    sync.Map
	StoreFlights   singleflight.Group
	TargetSections sync.Map
}

// DescribeSettings contains settings for the describe command output.
type DescribeSettings struct {
	IncludeEmpty *bool `yaml:"include_empty,omitempty" json:"include_empty,omitempty" mapstructure:"include_empty"`
	// EagerEvaluation disables the early-skip scope optimization for `--tags`/`--labels`
	// bulk Terraform selection and `list dependencies`: when true, every stack is fully
	// evaluated (templates, YAML functions, auth) before filtering, matching pre-optimization
	// behavior. Use as a rollback if a repo has templated metadata.tags/metadata.labels that
	// the lightweight scope pass cannot safely resolve. See
	// docs/fixes/2026-07-25-scope-before-evaluate-labels-tags-list-dependencies.md.
	EagerEvaluation *bool `yaml:"eager_evaluation,omitempty" json:"eager_evaluation,omitempty" mapstructure:"eager_evaluation"`
}

// DescribeAffected contains configuration for the `atmos describe affected` command.
type DescribeAffected struct {
	// Sections is the authoritative list of top-level component sections compared
	// when computing affected components. When set, it REPLACES the built-in defaults.
	// When empty, the built-in defaults are used. `metadata` and `settings` are always
	// evaluated via dedicated logic and are not controlled by this list.
	Sections []string `yaml:"sections,omitempty" json:"sections,omitempty" mapstructure:"sections"`
}

// Describe contains configuration for the describe command.
type Describe struct {
	Settings DescribeSettings `yaml:"settings,omitempty" json:"settings,omitempty" mapstructure:"settings"`
	Affected DescribeAffected `yaml:"affected,omitempty" json:"affected,omitempty" mapstructure:"affected"`
	// ErrorMode is the project-wide default for the `describe` commands' (`describe stacks`,
	// `describe affected`, `describe dependents`) `--error-mode` flag: how to handle a
	// recoverable per-value YAML function error (e.g. a Terraform backend that has not been
	// provisioned yet). Values: "strict", "warn" (default), "silent". An explicit --error-mode
	// flag or ATMOS_DESCRIBE_ERROR_MODE env var overrides this.
	ErrorMode string `yaml:"error_mode,omitempty" json:"error_mode,omitempty" mapstructure:"error_mode"`
	// Provenance is the project-wide default for `describe component --provenance`:
	// annotate the component configuration with the stack file each value came from.
	// Enabled by default (journaled in pkg/edition); an explicit --provenance flag
	// or ATMOS_DESCRIBE_PROVENANCE env var overrides this.
	Provenance bool `yaml:"provenance,omitempty" json:"provenance,omitempty" mapstructure:"provenance"`
	// Component configures `describe component` output.
	Component DescribeComponentSettings `yaml:"component,omitempty" json:"component,omitempty" mapstructure:"component"`
}

// DescribeComponentSettings configures `describe component` output.
type DescribeComponentSettings struct {
	// Filter selects the output scope: "schema" (default; only the sections a
	// stack manifest can define — vars, settings, env, backend, metadata, and
	// friends) or "full" (every internal field Atmos computes during
	// processing). Journaled in pkg/edition; ATMOS_DESCRIBE_COMPONENT_FILTER
	// overrides.
	Filter string `yaml:"filter,omitempty" json:"filter,omitempty" mapstructure:"filter"`
}

// ProfilesConfig defines configuration for the profiles system.
type ProfilesConfig struct {
	// BasePath is the custom directory for profile storage.
	// If relative, resolved from atmos.yaml directory.
	// If absolute, used as-is.
	BasePath string `yaml:"base_path,omitempty" json:"base_path,omitempty" mapstructure:"base_path"`

	// Default is the name of a profile loaded automatically when neither the
	// --profile flag nor the ATMOS_PROFILE environment variable is set.
	// The default is treated as implicit: an explicit --profile or ATMOS_PROFILE
	// always wins, and it does not suppress the interactive identity fallback.
	Default string `yaml:"default,omitempty" json:"default,omitempty" mapstructure:"default"`
}

// ConfigMetadata contains metadata about a configuration file or profile.
type ConfigMetadata struct {
	// Name is the name of the configuration or profile.
	Name string `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`

	// Description is a human-readable description.
	Description string `yaml:"description,omitempty" json:"description,omitempty" mapstructure:"description"`

	// Version is the semantic version of the configuration.
	Version string `yaml:"version,omitempty" json:"version,omitempty" mapstructure:"version"`

	// Tags are labels for filtering and organization.
	Tags []string `yaml:"tags,omitempty" json:"tags,omitempty" mapstructure:"tags"`

	// Deprecated: this configuration should no longer be used.
	Deprecated bool `yaml:"deprecated,omitempty" json:"deprecated,omitempty" mapstructure:"deprecated"`
}

// CLIConfigSources identifies the actual local inputs of one configuration load.
type CLIConfigSources struct {
	Loaded        []string
	SelectedFiles []string
	SelectedDirs  []string
}

// AtmosConfiguration structure represents schema for `atmos.yaml` CLI config.
type AtmosConfiguration struct {
	// ScriptStacks contains invocation-scoped standalone declarations.
	ScriptStacks     map[string]map[string]any `yaml:"-" json:"-" mapstructure:"-"`
	CLIConfigSources CLIConfigSources          `yaml:"-" json:"-" mapstructure:"-"`
	// ComponentConfigurations belongs to this invocation and is never serialized.
	ComponentConfigurations ComponentConfigurationRuntime `yaml:"-" json:"-" mapstructure:"-"`
	// ComponentProviderOptions are the provider options the user set for this invocation, by provider section.
	ComponentProviderOptions map[string]map[string]ComponentProviderOption `yaml:"-" json:"-" mapstructure:"-"`

	Scaffold *ScaffoldConfiguration `yaml:"scaffold,omitempty" json:"scaffold,omitempty" mapstructure:"scaffold"`
	// ScaffoldConfigLoaded distinguishes an empty effective catalog from a
	// configuration constructed by a caller that still needs catalog discovery.
	ScaffoldConfigLoaded bool          `yaml:"-" json:"-" mapstructure:"-"`
	Plugins              PluginsConfig `yaml:"plugins,omitempty" json:"plugins,omitempty" mapstructure:"plugins"`
	// PreserveStackLiterals is set only on a stack loader copy, including its nested includes.
	PreserveStackLiterals bool `yaml:"-" json:"-" mapstructure:"-"`
	// CompareComponentOutputs compares adapter-generated output bindings by reference during revision inspection.
	CompareComponentOutputs bool `yaml:"-" json:"-" mapstructure:"-"`
	// DeferStackIncludes preserves include expressions during static inspection without reading their sources.
	DeferStackIncludes bool `yaml:"-" json:"-" mapstructure:"-"`
	// AuthManager carries the same invocation-local manager passed by the caller.
	// Like ConfigAndStacksInfo.AuthManager, any avoids the auth/schema import cycle.
	AuthManager any `yaml:"-" json:"-" mapstructure:"-"`
	// DeferredEvaluation is owned by pkg/stack/deferred, not the authentication resolver.
	DeferredEvaluation *DeferredEvaluationContext `yaml:"-" json:"-" mapstructure:"-"`
	// ListEvaluationPaths carries the fields consumed by this list invocation.
	ListEvaluationPaths           [][]string         `yaml:"-" json:"-" mapstructure:"-"`
	BasePath                      string             `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	BasePathSource                string             `yaml:"-" json:"-" mapstructure:"-"`                                       // "runtime" if from env var/CLI/provider, "" if from config file.
	Edition                       string             `yaml:"edition,omitempty" json:"edition,omitempty" mapstructure:"edition"` // Date anchor ("YYYY", "YYYY-MM", or "YYYY-MM-DD") that pins defaults to how they stood on that date.
	Cast                          *CastConfig        `yaml:"cast,omitempty" json:"cast,omitempty" mapstructure:"cast"`
	Components                    Components         `yaml:"components" json:"components" mapstructure:"components"`
	Stacks                        Stacks             `yaml:"stacks" json:"stacks" mapstructure:"stacks"`
	Imports                       ImportsSettings    `yaml:"imports,omitempty" json:"imports,omitempty" mapstructure:"imports"`
	Workflows                     Workflows          `yaml:"workflows,omitempty" json:"workflows,omitempty" mapstructure:"workflows"`
	Logs                          Logs               `yaml:"logs,omitempty" json:"logs,omitempty" mapstructure:"logs"`
	Diagnostics                   Diagnostics        `yaml:"diagnostics" json:"diagnostics" mapstructure:"diagnostics"`
	Errors                        ErrorsConfig       `yaml:"errors,omitempty" json:"errors,omitempty" mapstructure:"errors"`
	Commands                      []Command          `yaml:"commands,omitempty" json:"commands,omitempty" mapstructure:"commands"`
	CommandAliases                CommandAliases     `yaml:"aliases,omitempty" json:"aliases,omitempty" mapstructure:"aliases"`
	Integrations                  Integrations       `yaml:"integrations,omitempty" json:"integrations,omitempty" mapstructure:"integrations"`
	Schemas                       map[string]any     `yaml:"schemas,omitempty" json:"schemas,omitempty" mapstructure:"schemas"`
	Templates                     Templates          `yaml:"templates,omitempty" json:"templates,omitempty" mapstructure:"templates"`
	Settings                      AtmosSettings      `yaml:"settings,omitempty" json:"settings,omitempty" mapstructure:"settings"`
	Describe                      Describe           `yaml:"describe,omitempty" json:"describe,omitempty" mapstructure:"describe"`
	StoresConfig                  store.StoresConfig `yaml:"stores,omitempty" json:"stores,omitempty" mapstructure:"stores"`
	Secrets                       SecretsConfig      `yaml:"secrets,omitempty" json:"secrets,omitempty" mapstructure:"secrets"`
	Vendor                        Vendor             `yaml:"vendor,omitempty" json:"vendor,omitempty" mapstructure:"vendor"`
	Initialized                   bool               `yaml:"initialized" json:"initialized" mapstructure:"initialized"`
	BasePathAbsolute              string             `yaml:"basePathAbsolute,omitempty" json:"basePathAbsolute,omitempty" mapstructure:"basePathAbsolute"`
	StacksBaseAbsolutePath        string             `yaml:"stacksBaseAbsolutePath,omitempty" json:"stacksBaseAbsolutePath,omitempty" mapstructure:"stacksBaseAbsolutePath"`
	IncludeStackAbsolutePaths     []string           `yaml:"includeStackAbsolutePaths,omitempty" json:"includeStackAbsolutePaths,omitempty" mapstructure:"includeStackAbsolutePaths"`
	ExcludeStackAbsolutePaths     []string           `yaml:"excludeStackAbsolutePaths,omitempty" json:"excludeStackAbsolutePaths,omitempty" mapstructure:"excludeStackAbsolutePaths"`
	TerraformDirAbsolutePath      string             `yaml:"terraformDirAbsolutePath,omitempty" json:"terraformDirAbsolutePath,omitempty" mapstructure:"terraformDirAbsolutePath"`
	HelmfileDirAbsolutePath       string             `yaml:"helmfileDirAbsolutePath,omitempty" json:"helmfileDirAbsolutePath,omitempty" mapstructure:"helmfileDirAbsolutePath"`
	PackerDirAbsolutePath         string             `yaml:"packerDirAbsolutePath,omitempty" json:"packerDirAbsolutePath,omitempty" mapstructure:"packerDirAbsolutePath"`
	AnsibleDirAbsolutePath        string             `yaml:"ansibleDirAbsolutePath,omitempty" json:"ansibleDirAbsolutePath,omitempty" mapstructure:"ansibleDirAbsolutePath"`
	KubernetesDirAbsolutePath     string             `yaml:"kubernetesDirAbsolutePath,omitempty" json:"kubernetesDirAbsolutePath,omitempty" mapstructure:"kubernetesDirAbsolutePath"`
	HelmDirAbsolutePath           string             `yaml:"helmDirAbsolutePath,omitempty" json:"helmDirAbsolutePath,omitempty" mapstructure:"helmDirAbsolutePath"`
	ContainerDirAbsolutePath      string             `yaml:"containerDirAbsolutePath,omitempty" json:"containerDirAbsolutePath,omitempty" mapstructure:"containerDirAbsolutePath"`
	CloudFormationDirAbsolutePath string             `yaml:"cloudFormationDirAbsolutePath,omitempty" json:"cloudFormationDirAbsolutePath,omitempty" mapstructure:"cloudFormationDirAbsolutePath"`
	VendorDirAbsolutePath         string             `yaml:"vendorDirAbsolutePath,omitempty" json:"vendorDirAbsolutePath,omitempty" mapstructure:"vendorDirAbsolutePath"`
	WorkflowsDirAbsolutePath      string             `yaml:"workflowsDirAbsolutePath,omitempty" json:"workflowsDirAbsolutePath,omitempty" mapstructure:"workflowsDirAbsolutePath"`
	StackConfigFilesRelativePaths []string           `yaml:"stackConfigFilesRelativePaths,omitempty" json:"stackConfigFilesRelativePaths,omitempty" mapstructure:"stackConfigFilesRelativePaths"`
	StackConfigFilesAbsolutePaths []string           `yaml:"stackConfigFilesAbsolutePaths,omitempty" json:"stackConfigFilesAbsolutePaths,omitempty" mapstructure:"stackConfigFilesAbsolutePaths"`
	StackType                     string             `yaml:"stackType,omitempty" json:"StackType,omitempty" mapstructure:"stackType"`
	Default                       bool               `yaml:"default" json:"default" mapstructure:"default"`
	Version                       Version            `yaml:"version,omitempty" json:"version,omitempty" mapstructure:"version"`
	Validate                      Validate           `yaml:"validate,omitempty" json:"validate,omitempty" mapstructure:"validate"`
	// Stores is never read from yaml, it is populated in processStoreConfig and it's used to pass to the populated store
	// registry through to the yaml parsing functions when !store is run and to pass the registry to the hooks
	// functions to be able to call stores from within hooks.
	Stores store.StoreRegistry `yaml:"stores_registry,omitempty" json:"stores_registry,omitempty" mapstructure:"stores_registry"`
	// SecretsAuth carries the auth-context resolver and effective default identity for cloud-KMS
	// SOPS providers (sops/aws-kms, sops/gcp-kms, sops/azure-kv). It is transient (never serialized)
	// and populated alongside the store auth resolver in the `atmos secret` and terraform code paths.
	SecretsAuth   *store.SecretsAuthContext `yaml:"-" json:"-" mapstructure:"-"`
	CliConfigPath string                    `yaml:"cli_config_path" json:"cli_config_path,omitempty" mapstructure:"cli_config_path"`
	// BasePathConfigDir is the directory of the --config/--config-path source that declared
	// (or, absent any declaration, the first source that contributed) base_path, used to resolve
	// a relative (dot-prefixed or empty) base_path correctly when multiple --config files or
	// --config-path directories are given. CliConfigPath itself becomes a ";"-joined multi-directory
	// string in that case, which is not a valid single directory to join a relative path against.
	// Transient, populated during LoadConfig, never serialized.
	BasePathConfigDir string `yaml:"-" json:"-" mapstructure:"-"`
	// ProfilesBasePathConfigDir is the directory of the --config file that declared
	// profiles.base_path, used to resolve a relative profiles.base_path correctly when multiple
	// --config files are given (cloudposse/atmos#2867: previously always resolved against the
	// FIRST --config file's directory regardless of which file actually declared it). Transient,
	// populated during LoadConfig, never serialized.
	ProfilesBasePathConfigDir string `yaml:"-" json:"-" mapstructure:"-"`
	// StandaloneFragmentsLoaded reports whether LoadConfig, having found no base config file,
	// merged the working directory's atmos.d/.atmos.d fragments over its built-in defaults.
	// Effective-file reporting reads this decision instead of re-deriving it from the final
	// edition pin, which a loaded fragment may have changed. Transient, never serialized.
	StandaloneFragmentsLoaded bool `yaml:"-" json:"-" mapstructure:"-"`
	// ActiveProfiles lists the profiles LoadConfig applied (--profile, ATMOS_PROFILE, or
	// profiles.default), exactly as typed, without duplicates, in activation order. Transient,
	// populated during LoadConfig, never serialized.
	ActiveProfiles  []string               `yaml:"-" json:"-" mapstructure:"-"`
	Import          ConfigImports          `yaml:"import" json:"import" mapstructure:"import"`
	Docs            Docs                   `yaml:"docs,omitempty" json:"docs,omitempty" mapstructure:"docs"`
	Auth            AuthConfig             `yaml:"auth,omitempty" json:"auth,omitempty" mapstructure:"auth"`
	Container       ContainerConfig        `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"`
	Compositions    map[string]Composition `yaml:"compositions,omitempty" json:"compositions,omitempty" mapstructure:"compositions"`
	Env             map[string]string      `yaml:"env,omitempty" json:"env,omitempty" mapstructure:"-"` // mapstructure:"-" avoids collision with Command.Env []CommandEnv.
	CaseMaps        *casemap.CaseMaps      `yaml:"-" json:"-" mapstructure:"-"`                         // Stores original case for YAML map keys (Viper lowercases them).
	Profiler        profiler.Config        `yaml:"profiler,omitempty" json:"profiler,omitempty" mapstructure:"profiler"`
	TrackProvenance bool                   `yaml:"track_provenance,omitempty" json:"track_provenance,omitempty" mapstructure:"track_provenance"`
	Toolchain       Toolchain              `yaml:"toolchain,omitempty" json:"toolchain,omitempty" mapstructure:"toolchain"`
	Git             GitConfig              `yaml:"git,omitempty" json:"git,omitempty" mapstructure:"git"`
	Init            InitConfig             `yaml:"init,omitempty" json:"init,omitempty" mapstructure:"init"`
	Devcontainer    map[string]any         `yaml:"devcontainer,omitempty" json:"devcontainer,omitempty" mapstructure:"devcontainer"`
	Profiles        ProfilesConfig         `yaml:"profiles,omitempty" json:"profiles,omitempty" mapstructure:"profiles"`
	Metadata        ConfigMetadata         `yaml:"metadata,omitempty" json:"metadata,omitempty" mapstructure:"metadata"`
	// List holds command-specific list configurations (list.components, list.instances, list.stacks).
	List TopLevelListConfig `yaml:"list,omitempty" json:"list,omitempty" mapstructure:"list"`
	CI   CIConfig           `yaml:"ci,omitempty" json:"ci,omitempty" mapstructure:"ci"`
	// AI settings.
	AI AISettings `yaml:"ai,omitempty" json:"ai,omitempty" mapstructure:"ai"`
	// AWS settings.
	AWS AWSSettings `yaml:"aws,omitempty" json:"aws,omitempty" mapstructure:"aws"`
	// MCP (Model Context Protocol) server settings.
	MCP MCPSettings `yaml:"mcp,omitempty" json:"mcp,omitempty" mapstructure:"mcp"`
	// LSP settings.
	LSP LSPSettings `yaml:"lsp,omitempty" json:"lsp,omitempty" mapstructure:"lsp"`
	// Artifacts configures artifact repositories and signature verification policy.
	Artifacts ArtifactConfig `yaml:"artifacts,omitempty" json:"artifacts,omitempty" mapstructure:"artifacts"`
}

// CastConfig configures Atmos cast recording behavior.
type CastConfig struct {
	Recording *CastRecordingConfig `yaml:"recording,omitempty" json:"recording,omitempty" mapstructure:"recording"`
	Session   *CastSessionConfig   `yaml:"session,omitempty" json:"session,omitempty" mapstructure:"session"`
}

// CastSessionConfig configures defaults for session-mode cast recordings.
type CastSessionConfig struct {
	// ShellInit is the default shell initialization for session-mode casts: "clean" (default),
	// "user", or a path to an rc file. A cast step's own shell_init field takes precedence.
	ShellInit string `yaml:"shell_init,omitempty" json:"shell_init,omitempty" mapstructure:"shell_init"`
}

// CastRecordingConfig configures automatic cast recording options.
type CastRecordingConfig struct {
	Enabled  bool   `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	BasePath string `yaml:"base_path,omitempty" json:"base_path,omitempty" mapstructure:"base_path"`
	Input    bool   `yaml:"input,omitempty" json:"input,omitempty" mapstructure:"input"`
	Width    int    `yaml:"width,omitempty" json:"width,omitempty" mapstructure:"width"`
	Height   int    `yaml:"height,omitempty" json:"height,omitempty" mapstructure:"height"`
}

// GetCastRecordingConfig returns cast recording settings or zero values when
// cast recording is not configured.
func (m *AtmosConfiguration) GetCastRecordingConfig() CastRecordingConfig {
	if m == nil || m.Cast == nil || m.Cast.Recording == nil {
		return CastRecordingConfig{}
	}
	return *m.Cast.Recording
}

func (m *AtmosConfiguration) GetSchemaRegistry(key string) SchemaRegistry {
	atmosSchemaInterface, interfaceOk := m.Schemas[key]
	var manifestSchema SchemaRegistry
	atmosSchemaFound := false
	if interfaceOk {
		manifestSchema, atmosSchemaFound = atmosSchemaInterface.(SchemaRegistry)
	}
	if atmosSchemaFound {
		return manifestSchema
	}
	return SchemaRegistry{}
}

// SetSchemaRegistry stores a SchemaRegistry under the given key, lazily
// initializing the Schemas map when it is nil. A nil map occurs when the loaded
// `atmos.yaml` has no `schemas:` section (mapstructure leaves the field nil), so
// callers applying flag/env overrides must use this setter instead of a raw
// map assignment to avoid an "assignment to entry in nil map" panic.
func (m *AtmosConfiguration) SetSchemaRegistry(key string, registry SchemaRegistry) {
	if m.Schemas == nil {
		m.Schemas = make(map[string]any)
	}
	m.Schemas[key] = registry
}

// SetResourcePath stores a ResourcePath under the given key, lazily initializing the
// Schemas map when it is nil. Like SetSchemaRegistry, it exists so flag and environment
// variable overrides of the `jsonschema`, `opa` and `cue` base paths do not panic with
// "assignment to entry in nil map" when the loaded `atmos.yaml` has no `schemas:` section.
func (m *AtmosConfiguration) SetResourcePath(key string, resourcePath ResourcePath) {
	if m.Schemas == nil {
		m.Schemas = make(map[string]any)
	}
	m.Schemas[key] = resourcePath
}

func (m *AtmosConfiguration) GetResourcePath(key string) ResourcePath {
	atmosSchemaInterface, interfaceOk := m.Schemas[key]
	var resourcePath ResourcePath
	atmosSchemaFound := false
	if interfaceOk {
		resourcePath, atmosSchemaFound = atmosSchemaInterface.(ResourcePath)
	}
	if atmosSchemaFound {
		return resourcePath
	}
	return ResourcePath{}
}

// Custom YAML unmarshaler for `Schemas`.
func (m *AtmosConfiguration) UnmarshalYAML(value *yaml.Node) error {
	type Alias AtmosConfiguration // Prevent recursion
	aux := &struct {
		Schemas map[string]yaml.Node `yaml:"schemas"`
		*Alias
	}{
		Alias: (*Alias)(m),
	}

	// Decode the full struct (preserves other fields)
	if err := value.Decode(aux); err != nil {
		return err
	}

	// Process Schemas map and pre-cast values
	m.Schemas = make(map[string]interface{})
	for key := range aux.Schemas {
		node := aux.Schemas[key]
		// Try decoding as string
		var strVal string
		if err := node.Decode(&strVal); err == nil {
			m.Schemas[key] = strVal
			continue
		}

		if key == "cue" || key == "opa" || key == "jsonschema" {
			var temp ResourcePath
			if err := node.Decode(&temp); err == nil {
				m.Schemas[key] = temp
				continue
			}
		}

		// Try decoding as Manifest struct
		var manifest SchemaRegistry
		if err := node.Decode(&manifest); err == nil {
			m.Schemas[key] = manifest
			continue
		}

		// If neither works, keep it as raw YAML node (fallback)
		m.Schemas[key] = node
	}

	return nil
}

func (a *AtmosConfiguration) ProcessSchemas() {
	for key := range a.Schemas {
		if key == "cue" || key == "opa" || key == "jsonschema" {
			a.processResourceSchema(key)
			continue
		}
		a.processManifestSchemas(key)
	}
}

func (a *AtmosConfiguration) processManifestSchemas(key string) {
	val, exists := a.Schemas[key]
	if !exists {
		return
	}
	// Marshal the interface{} to JSON
	data, err := json.Marshal(val)
	if err != nil {
		return
	}
	// Unmarshal JSON into ResourcePath struct
	var schemasStruct SchemaRegistry
	if err := json.Unmarshal(data, &schemasStruct); err != nil {
		return
	}
	a.Schemas[key] = schemasStruct
}

func (a *AtmosConfiguration) processResourceSchema(key string) {
	val, exists := a.Schemas[key]
	if !exists {
		return
	}
	// Marshal the interface{} to JSON
	data, err := json.Marshal(val)
	if err != nil {
		return
	}

	// Unmarshal JSON into ResourcePath struct
	var resource ResourcePath
	if err := json.Unmarshal(data, &resource); err != nil {
		return
	}
	a.Schemas[key] = resource
}

// GetCaseSensitiveMap returns the specified map with original key casing restored.
// This compensates for Viper lowercasing all YAML map keys.
// Supported paths: "env", "templates.settings.env".
func (a *AtmosConfiguration) GetCaseSensitiveMap(path string) map[string]string {
	var source map[string]string
	switch path {
	case "env":
		source = a.Env
	case "templates.settings.env":
		source = a.Templates.Settings.Env
	default:
		return nil
	}

	if a.CaseMaps == nil {
		return source
	}
	return a.CaseMaps.ApplyCase(path, source)
}

type Validate struct {
	// Format is the project-wide default for human validation output. Individual
	// validators may provide a more specific setting (for example
	// validate.editorconfig.format).
	Format       string       `yaml:"format,omitempty" json:"format,omitempty" mapstructure:"format" validate:"omitempty,oneof=text rich"`
	EditorConfig EditorConfig `yaml:"editorconfig,omitempty" json:"editorconfig,omitempty" mapstructure:"editorconfig"`
}

type EditorConfig struct {
	IgnoreDefaults  bool     `yaml:"ignore_defaults,omitempty" json:"ignore_defaults,omitempty" mapstructure:"ignore_defaults"`
	DryRun          bool     `yaml:"dry_run,omitempty" json:"dry_run,omitempty" mapstructure:"dry_run"`
	Format          string   `yaml:"format,omitempty" json:"format,omitempty" mapstructure:"format"`
	ConfigFilePaths []string `yaml:"config_file_paths,omitempty" json:"config_file_paths,omitempty" mapstructure:"config_file_paths"`
	Exclude         []string `yaml:"exclude,omitempty" json:"exclude,omitempty" mapstructure:"exclude"` // Glob patterns for files to exclude
	Init            bool     `yaml:"init,omitempty" json:"init,omitempty" mapstructure:"init"`

	DisableEndOfLine              bool `yaml:"disable_end_of_line,omitempty" json:"disable_end_of_line,omitempty" mapstructure:"disable_end_of_line"`
	DisableInsertFinalNewline     bool `yaml:"disable_insert_final_newline,omitempty" json:"disable_insert_final_newline,omitempty" mapstructure:"disable_insert_final_newline"`
	DisableIndentation            bool `yaml:"disable_indentation,omitempty" json:"disable_indentation,omitempty" mapstructure:"disable_indentation"`
	DisableIndentSize             bool `yaml:"disable_indent_size,omitempty" json:"disable_indent_size,omitempty" mapstructure:"disable_indent_size"`
	DisableMaxLineLength          bool `yaml:"disable_max_line_length,omitempty" json:"disable_max_line_length,omitempty" mapstructure:"disable_max_line_length"`
	DisableTrimTrailingWhitespace bool `yaml:"disable_trim_trailing_whitespace,omitempty" json:"disable_trim_trailing_whitespace,omitempty" mapstructure:"disable_trim_trailing_whitespace"`
}

// DefaultToolchainDownloadIdleTimeout bounds inactivity during a regular tool download.
const DefaultToolchainDownloadIdleTimeout = 30 * time.Second

// Toolchain configures the built-in CLI toolchain management system for installing and managing external tools.
type Toolchain struct {
	// Prefer orders eligible installers for system requirements. The default is host, then atmos.
	Prefer          []string                  `yaml:"prefer,omitempty" json:"prefer,omitempty" mapstructure:"prefer" jsonschema:"enum=host,enum=brew,enum=apt,enum=apk,enum=nix,enum=atmos"`
	InstallPath     string                    `yaml:"install_path" json:"install_path" mapstructure:"install_path"`
	MaxConcurrency  int                       `yaml:"max_concurrency,omitempty" json:"max_concurrency,omitempty" mapstructure:"max_concurrency"`
	FilePath        string                    `yaml:"file_path" json:"file_path" mapstructure:"file_path"`
	ToolsDir        string                    `yaml:"tools_dir" json:"tools_dir" mapstructure:"tools_dir"`
	VersionsFile    string                    `yaml:"versions_file" json:"versions_file" mapstructure:"versions_file"`
	LockFile        string                    `yaml:"lock_file,omitempty" json:"lock_file,omitempty" mapstructure:"lock_file"`
	UseToolVersions bool                      `yaml:"use_tool_versions" json:"use_tool_versions" mapstructure:"use_tool_versions"`
	UseLockFile     bool                      `yaml:"use_lock_file" json:"use_lock_file" mapstructure:"use_lock_file"`
	FrozenLockFile  bool                      `yaml:"frozen_lock_file" json:"frozen_lock_file" mapstructure:"frozen_lock_file"`
	Verification    *ToolchainVerification    `yaml:"verification,omitempty" json:"verification,omitempty" mapstructure:"verification"`
	Registries      []ToolchainRegistry       `yaml:"registries,omitempty" json:"registries,omitempty" mapstructure:"registries"`
	Aliases         map[string]string         `yaml:"aliases,omitempty" json:"aliases,omitempty" mapstructure:"aliases"`
	Proxies         map[string]ToolchainProxy `yaml:"proxies,omitempty" json:"proxies,omitempty" mapstructure:"proxies"`
	// DownloadIdleTimeout overrides the regular release and development artifact idle timeouts.
	// When omitted, the download path uses its own default.
	DownloadIdleTimeout time.Duration `yaml:"download_idle_timeout,omitempty" json:"download_idle_timeout,omitempty" mapstructure:"download_idle_timeout"`
	// Install controls which tools Atmos installs automatically when a command, workflow,
	// hook, or component run needs them: `never` installs nothing, `declared` installs only
	// explicit `dependencies.tools` (and, for workflows, every `.tool-versions` tool), `auto`
	// (default since 2026-10-09; a project pinned to an earlier edition gets `declared`
	// restored) also installs a component's own executable when `.tool-versions` pins it, and
	// `always` installs every `.tool-versions` tool for every run.
	Install ToolchainInstall `yaml:"install,omitempty" json:"install,omitempty" mapstructure:"install" jsonschema:"enum=,enum=never,enum=declared,enum=auto,enum=always"`
}

// ToolchainProxy exposes a toolchain binary under a command name. The tool is
// resolved through Toolchain.Aliases and args are prepended to user arguments.
type ToolchainProxy struct {
	Tool string   `yaml:"tool" json:"tool" mapstructure:"tool"`
	Args []string `yaml:"args,omitempty" json:"args,omitempty" mapstructure:"args"`
}

// ToolchainVerification configures package integrity and signature checks.
type ToolchainVerification struct {
	Checksums       string `yaml:"checksums,omitempty" json:"checksums,omitempty" mapstructure:"checksums"`
	Signatures      string `yaml:"signatures,omitempty" json:"signatures,omitempty" mapstructure:"signatures"`
	VerifierInstall string `yaml:"verifier_install,omitempty" json:"verifier_install,omitempty" mapstructure:"verifier_install"`
	VerifierTrust   string `yaml:"verifier_trust,omitempty" json:"verifier_trust,omitempty" mapstructure:"verifier_trust"`
}

// ToolchainRegistry defines a registry source for tool metadata.
type ToolchainRegistry struct {
	Name     string         `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	Type     string         `yaml:"type" json:"type" mapstructure:"type"` // aqua, atmos, mise
	Source   string         `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	Ref      string         `yaml:"ref,omitempty" json:"ref,omitempty" mapstructure:"ref"` // Git ref (tag, branch, or commit) to pin registry version.
	Priority int            `yaml:"priority,omitempty" json:"priority,omitempty" mapstructure:"priority"`
	Tools    map[string]any `yaml:"tools,omitempty" json:"tools,omitempty" mapstructure:"tools"` // For inline atmos-type registries
}

type Terminal struct {
	MaxWidth           int                `yaml:"max_width" json:"max_width" mapstructure:"max_width"`
	Pager              string             `yaml:"pager" json:"pager" mapstructure:"pager"`
	Unicode            bool               `yaml:"unicode" json:"unicode" mapstructure:"unicode"`
	SyntaxHighlighting SyntaxHighlighting `yaml:"syntax_highlighting" json:"syntax_highlighting" mapstructure:"syntax_highlighting"`
	Color              bool               `yaml:"color" json:"color" mapstructure:"color"`
	NoColor            bool               `yaml:"no_color" json:"no_color" mapstructure:"no_color" jsonschema_extras:"deprecated=true,x-atmos-replacement=settings.terminal.color (invert the value)"` // Deprecated in config, use Color instead
	ForceColor         bool               `yaml:"-" json:"-" mapstructure:"force_color"`                                                                                                               // ENV-only: ATMOS_FORCE_COLOR
	Speed              float64            `yaml:"speed,omitempty" json:"speed,omitempty" mapstructure:"speed"`
	TabWidth           int                `yaml:"tab_width,omitempty" json:"tab_width,omitempty" mapstructure:"tab_width"`
	Title              bool               `yaml:"title,omitempty" json:"title,omitempty" mapstructure:"title"`
	Alerts             bool               `yaml:"alerts,omitempty" json:"alerts,omitempty" mapstructure:"alerts"`
	Mask               MaskSettings       `yaml:"mask,omitempty" json:"mask,omitempty" mapstructure:"mask"`
	Theme              string             `yaml:"theme,omitempty" json:"theme,omitempty" mapstructure:"theme"`
	Help               HelpSettings       `yaml:"help,omitempty" json:"help,omitempty" mapstructure:"help"`
	// Links selects how a URL the user opens by hand (such as an AWS sign-in
	// link too long for a dialog box) is delivered: `auto` (default) uses a
	// clickable OSC 8 hyperlink when the terminal is known to support one and
	// the raw URL otherwise, `osc8` always uses the hyperlink, `clipboard`
	// copies the URL to the clipboard, and `raw` always prints the full URL.
	// Overridden by ATMOS_TERMINAL_LINKS and --links. In `auto` mode,
	// FORCE_HYPERLINK=1 or FORCE_HYPERLINK=0 overrides terminal detection.
	// When stderr is not a terminal (piped, redirected, or in CI), every mode,
	// including `osc8` and `clipboard`, prints the raw URL. On a terminal, a
	// `clipboard` copy can still fail; Atmos then prints the raw URL as well.
	Links string `yaml:"links,omitempty" json:"links,omitempty" mapstructure:"links" jsonschema:"enum=,enum=auto,enum=osc8,enum=clipboard,enum=raw"`
}

// HelpSettings controls how `--help` output is rendered.
type HelpSettings struct {
	// Filter renders a focused bare `--help` (local flags only, no GLOBAL FLAGS
	// section, with a `--help=all` hint). Enabled by default (journaled in
	// pkg/edition); disable to restore the full pre-filter help output.
	Filter bool `yaml:"filter" json:"filter" mapstructure:"filter"`
}

// MaskSettings contains configuration for sensitive data masking.
type MaskSettings struct {
	Enabled     bool     `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	Replacement string   `yaml:"replacement,omitempty" json:"replacement,omitempty" mapstructure:"replacement"` // Custom replacement string (default: ***MASKED***)
	Patterns    []string `yaml:"patterns,omitempty" json:"patterns,omitempty" mapstructure:"patterns"`          // Custom regex patterns to mask
	Literals    []string `yaml:"literals,omitempty" json:"literals,omitempty" mapstructure:"literals"`          // Custom literal values to mask
}

// IsPagerEnabled reports whether a pager should be used based on Terminal.Pager.
// It returns true if the pager is explicitly enabled or set to a specific pager command,
// and false if disabled or not configured.
func (t *Terminal) IsPagerEnabled() bool {
	// Pager is disabled by default.
	// Only enabled if explicitly set to true/on/yes/1 or a pager command.
	p := strings.ToLower(strings.TrimSpace(t.Pager))
	if p == "" || p == "false" || p == "off" || p == "no" || p == "n" || p == "0" {
		return false
	}
	// Enable for true/on/yes/1 or specific pager commands like "less", "more".
	return true
}

// IsColorEnabled determines if color output should be enabled.
// The isTTY parameter provides the default when Color is not explicitly set.
func (t *Terminal) IsColorEnabled(isTTY bool) bool {
	// NoColor takes precedence - force disable.
	if t.NoColor {
		return false
	}
	// If Color is explicitly set to true, force enable.
	if t.Color {
		return true
	}
	// Otherwise, fall back to TTY detection.
	return isTTY
}

type SyntaxHighlighting struct {
	Enabled     bool   `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	Lexer       string `yaml:"lexer" json:"lexer" mapstructure:"lexer"`
	Formatter   string `yaml:"formatter" json:"formatter" mapstructure:"formatter"`
	Theme       string `yaml:"theme" json:"theme" mapstructure:"theme"`
	LineNumbers bool   `yaml:"line_numbers" json:"line_numbers" mapstructure:"line_numbers"`
	Wrap        bool   `yaml:"wrap" json:"wrap" mapstructure:"wrap"`
}

// AtmosYAMLSettings controls YAML parsing behavior for stack files.
type AtmosYAMLSettings struct {
	// KeyDelimiter enables nested key expansion in stack YAML files.
	// When set (e.g., "."), unquoted keys containing the delimiter are expanded
	// into nested map structures (e.g., "a.b: v" becomes "a: {b: v}").
	// Quoted keys are preserved as literal keys.
	// Empty string (default) disables expansion, preserving current behavior.
	KeyDelimiter string `yaml:"key_delimiter" json:"key_delimiter" mapstructure:"key_delimiter"`
}

type AtmosSettings struct {
	Functions         FunctionSettings  `yaml:"functions,omitempty" json:"functions,omitempty" mapstructure:"functions"`
	ListMergeStrategy string            `yaml:"list_merge_strategy" json:"list_merge_strategy" mapstructure:"list_merge_strategy"`
	Terminal          Terminal          `yaml:"terminal,omitempty" json:"terminal,omitempty" mapstructure:"terminal"`
	YAML              AtmosYAMLSettings `yaml:"yaml,omitempty" json:"yaml,omitempty" mapstructure:"yaml"`
	// Experimental controls how experimental features are handled.
	// Values: "silence" (no output), "disable" (disabled), "warn", "warn-daily" (default, once per feature every 24 hours), "error" (exit).
	Experimental string `yaml:"experimental" json:"experimental" mapstructure:"experimental"`
	// Deprecated: this was moved to top-level Atmos config
	Docs                 Docs             `yaml:"docs,omitempty" json:"docs,omitempty" mapstructure:"docs" jsonschema_extras:"deprecated=true,x-atmos-replacement=docs"`
	Markdown             MarkdownSettings `yaml:"markdown,omitempty" json:"markdown,omitempty" mapstructure:"markdown"`
	InjectGithubToken    bool             `yaml:"inject_github_token,omitempty" mapstructure:"inject_github_token"`
	GithubToken          string           `yaml:"github_token,omitempty" mapstructure:"github_token"`
	AtmosGithubToken     string           `yaml:"atmos_github_token,omitempty" mapstructure:"atmos_github_token"`
	AtmosProGithubToken  string           `yaml:"atmos_pro_github_token,omitempty" mapstructure:"atmos_pro_github_token"`
	GithubUsername       string           `yaml:"github_username,omitempty" mapstructure:"github_username"`
	InjectBitbucketToken bool             `yaml:"inject_bitbucket_token,omitempty" mapstructure:"inject_bitbucket_token"`
	BitbucketToken       string           `yaml:"bitbucket_token,omitempty" mapstructure:"bitbucket_token"`
	AtmosBitbucketToken  string           `yaml:"atmos_bitbucket_token,omitempty" mapstructure:"atmos_bitbucket_token"`
	BitbucketUsername    string           `yaml:"bitbucket_username,omitempty" mapstructure:"bitbucket_username"`
	InjectGitlabToken    bool             `yaml:"inject_gitlab_token,omitempty" mapstructure:"inject_gitlab_token"`
	AtmosGitlabToken     string           `yaml:"atmos_gitlab_token,omitempty" mapstructure:"atmos_gitlab_token"`
	GitlabToken          string           `yaml:"gitlab_token,omitempty" mapstructure:"gitlab_token"`
	// Atmos Pro integration settings
	Pro ProSettings `yaml:"pro,omitempty" json:"pro,omitempty" mapstructure:"pro"`
	// Telemetry settings
	Telemetry TelemetrySettings `yaml:"telemetry,omitempty" json:"telemetry,omitempty" mapstructure:"telemetry"`
	// Provision contains global defaults for provisioning.
	Provision ProvisionSettings `yaml:"provision,omitempty" json:"provision,omitempty" mapstructure:"provision"`
	// Metrics controls local command-execution resource-usage display.
	Metrics MetricsSettings `yaml:"metrics,omitempty" json:"metrics,omitempty" mapstructure:"metrics"`
}

// TelemetrySettings contains configuration for telemetry collection.
type TelemetrySettings struct {
	Enabled  bool   `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty" mapstructure:"endpoint"`
	Token    string `yaml:"token,omitempty" json:"token,omitempty" mapstructure:"token"`
	Logging  bool   `yaml:"logging" json:"logging" mapstructure:"logging"`
}

// ProvisionSettings contains global defaults for provisioning.
//
// A global default for workdir provisioning is NOT configured here. It belongs in the stack
// configuration under the toolchain section (`terraform.provision`, `helmfile.provision`, etc.),
// consistent with global `vars`, `metadata`, and `secrets`. Component-level `provision` values
// override that stack-level default. See #3197.
type ProvisionSettings struct {
	// Default is the name of the target used by apply/deploy when no --target is given.
	Default string `yaml:"default,omitempty" json:"default,omitempty" mapstructure:"default"`
	// Targets maps target names to delivery destinations for rendered artifacts.
	Targets map[string]ProvisionTarget `yaml:"targets,omitempty" json:"targets,omitempty" mapstructure:"targets"`
}

// ProvisionTarget is a delivery destination for a rendered artifact, selected by
// its kind (e.g. "git", "kubernetes"). Kind-specific fields below are interpreted
// by the registered target provisioner for that kind.
type ProvisionTarget struct {
	// Kind selects the target provisioner (e.g. "git", "kubernetes").
	Kind string `yaml:"kind" json:"kind" mapstructure:"kind"`
	// Packaging names the aws/s3 target used to package a CloudFormation deployment template.
	Packaging string `yaml:"packaging,omitempty" json:"packaging,omitempty" mapstructure:"packaging"`
	// Repository references a top-level git.repositories.<name> (git kind).
	Repository string `yaml:"repository,omitempty" json:"repository,omitempty" mapstructure:"repository"`
	// Path is the destination path inside the deployment repository (git kind, supports templates).
	Path string `yaml:"path,omitempty" json:"path,omitempty" mapstructure:"path"`
	// Auth selects the Atmos Auth identity used for the delivery (overrides the repository default).
	Auth ProvisionTargetAuth `yaml:"auth,omitempty" json:"auth,omitempty" mapstructure:"auth"`
	// Commit controls the commit message and signing for the delivery (git kind).
	Commit ProvisionTargetCommit `yaml:"commit,omitempty" json:"commit,omitempty" mapstructure:"commit"`
	// PullRequest publishes the delivery on a feature branch and opens/updates a pull request (git kind).
	PullRequest ProvisionTargetPullRequest `yaml:"pull_request,omitempty" json:"pull_request,omitempty" mapstructure:"pull_request"`
	// Bucket is the destination S3 bucket for packaged template/asset uploads (aws/s3 kind).
	Bucket string `yaml:"bucket,omitempty" json:"bucket,omitempty" mapstructure:"bucket"`
	// Prefix is the destination key prefix within Bucket (aws/s3 kind).
	Prefix string `yaml:"prefix,omitempty" json:"prefix,omitempty" mapstructure:"prefix"`
	// Region is the bucket's region (aws/s3 kind). Required: it builds the
	// https:// TemplateURL CreateChangeSet needs for a packaged template, and
	// unlike the CloudFormation client's own region resolution there is no
	// reliable way to recover it after the S3 upload has already happened.
	Region string `yaml:"region,omitempty" json:"region,omitempty" mapstructure:"region"`
	// Accounts are the target AWS account IDs for stack instances (aws/stackset kind, self-managed permissions).
	Accounts []string `yaml:"accounts,omitempty" json:"accounts,omitempty" mapstructure:"accounts"`
	// Regions are the target AWS regions for stack instances (aws/stackset kind).
	Regions []string `yaml:"regions,omitempty" json:"regions,omitempty" mapstructure:"regions"`
	// PermissionModel is "SELF_MANAGED" (default) or "SERVICE_MANAGED" (aws/stackset kind).
	PermissionModel string `yaml:"permission_model,omitempty" json:"permission_model,omitempty" mapstructure:"permission_model"`
	// AdministrationRoleArn is the IAM role CloudFormation assumes to create/manage the StackSet (aws/stackset kind, self-managed permissions).
	AdministrationRoleArn string `yaml:"administration_role_arn,omitempty" json:"administration_role_arn,omitempty" mapstructure:"administration_role_arn"`
	// ExecutionRoleName is the IAM role name CloudFormation assumes in each target account (aws/stackset kind, self-managed permissions).
	ExecutionRoleName string `yaml:"execution_role_name,omitempty" json:"execution_role_name,omitempty" mapstructure:"execution_role_name"`
}

// ProvisionTargetAuth selects the Atmos Auth identity for a delivery.
type ProvisionTargetAuth struct {
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

// ProvisionTargetCommit controls commit message and signing for a git delivery.
type ProvisionTargetCommit struct {
	// Message is the commit message (supports templates).
	Message string `yaml:"message,omitempty" json:"message,omitempty" mapstructure:"message"`
	// Signing mode: "auto" (git config decides), "always" (-S), or "never" (--no-gpg-sign).
	Signing string `yaml:"signing,omitempty" json:"signing,omitempty" mapstructure:"signing"`
}

// ProvisionTargetPullRequest configures pull-request publishing for a git delivery.
// The base is the repository's branch (else the remote default branch) and the forge
// (GitHub or Azure DevOps) is detected from the repository URI.
type ProvisionTargetPullRequest struct {
	// Enabled commits to a head branch and opens/updates a pull request instead of pushing to the base branch.
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	// Branch is the head branch name. Default: atmos/<target>/<stack>/<component>.
	Branch string `yaml:"branch,omitempty" json:"branch,omitempty" mapstructure:"branch"`
	// Title is the pull request title (supports templates).
	Title string `yaml:"title,omitempty" json:"title,omitempty" mapstructure:"title"`
	// Body is the pull request markdown body (supports templates).
	Body string `yaml:"body,omitempty" json:"body,omitempty" mapstructure:"body"`
	// Labels are applied to the pull request.
	Labels []string `yaml:"labels,omitempty" json:"labels,omitempty" mapstructure:"labels"`
	// Draft opens the pull request as a draft.
	Draft bool `yaml:"draft,omitempty" json:"draft,omitempty" mapstructure:"draft"`
	// Reviewers are requested on the pull request.
	Reviewers []string `yaml:"reviewers,omitempty" json:"reviewers,omitempty" mapstructure:"reviewers"`
	// Assignees are assigned to the pull request (not supported by Azure DevOps).
	Assignees []string `yaml:"assignees,omitempty" json:"assignees,omitempty" mapstructure:"assignees"`
}

type Docs struct {
	// Deprecated: this has moved to `settings.terminal.max-width`
	MaxWidth int `yaml:"max-width" json:"max_width" mapstructure:"max-width" jsonschema_extras:"deprecated=true,x-atmos-replacement=settings.terminal.max-width"`
	// Deprecated: this has moved to `settings.terminal.pagination`
	Pagination bool                    `yaml:"pagination" json:"pagination" mapstructure:"pagination" jsonschema_extras:"deprecated=true,x-atmos-replacement=settings.terminal.pagination"`
	Generate   map[string]DocsGenerate `yaml:"generate,omitempty" json:"generate,omitempty" mapstructure:"generate"`
}

type Templates struct {
	Settings TemplatesSettings `yaml:"settings" json:"settings" mapstructure:"settings"`
}

type TemplatesSettings struct {
	Enabled     bool                      `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	Sprig       TemplatesSettingsSprig    `yaml:"sprig" json:"sprig" mapstructure:"sprig"`
	Gomplate    TemplatesSettingsGomplate `yaml:"gomplate" json:"gomplate" mapstructure:"gomplate"`
	Delimiters  []string                  `yaml:"delimiters,omitempty" json:"delimiters,omitempty" mapstructure:"delimiters"`
	Evaluations int                       `yaml:"evaluations,omitempty" json:"evaluations,omitempty" mapstructure:"evaluations"`
	Env         map[string]string         `yaml:"env,omitempty" json:"env,omitempty" mapstructure:"-"` // mapstructure:"-" avoids collision with Command.Env []CommandEnv.
	// IgnoreMissingTemplateValues is the global default for ignoring missing template values.
	// When true, template processing will not fail if a template variable is missing.
	// This can be overridden per-import using the import's own ignore_missing_template_values setting.
	IgnoreMissingTemplateValues bool `yaml:"ignore_missing_template_values,omitempty" json:"ignore_missing_template_values,omitempty" mapstructure:"ignore_missing_template_values"`
}

type TemplatesSettingsSprig struct {
	Enabled bool `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
}

type TemplatesSettingsGomplateDatasource struct {
	Url     string              `yaml:"url" json:"url" mapstructure:"url"`
	Headers map[string][]string `yaml:"headers" json:"headers" mapstructure:"headers"`
}

type TemplatesSettingsGomplate struct {
	Enabled      bool                                           `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	Experimental *bool                                          `yaml:"experimental,omitempty" json:"experimental,omitempty" mapstructure:"experimental,omitempty"`
	Timeout      int                                            `yaml:"timeout" json:"timeout" mapstructure:"timeout"`
	Datasources  map[string]TemplatesSettingsGomplateDatasource `yaml:"datasources" json:"datasources" mapstructure:"datasources"`
}

// SourceSettings holds global source configuration defaults for JIT-vendored components.
type SourceSettings struct {
	// TTL is the default cache duration for JIT-vendored sources.
	// Applied to all components unless overridden per-component.
	// If not set, cached sources are reused indefinitely.
	TTL string `yaml:"ttl,omitempty" json:"ttl,omitempty" mapstructure:"ttl"`
}

type Terraform struct {
	// ConfigurationProviders contains opt-in configuration formats such as Terragrunt.
	ConfigurationProviders map[string]ComponentConfiguration `yaml:",inline" json:"-" mapstructure:",remain"`
	// UnknownSections lists, sorted, the keys under `components.terraform` that are neither a
	// built-in setting nor a mapping marked with `enabled` or `provider`. The loader drops them
	// before decoding and records their names here, so validation can report them. They are
	// never decoded or serialized.
	UnknownSections []string `yaml:"-" json:"-" mapstructure:"-"`

	BasePath                string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	ApplyAutoApprove        bool   `yaml:"apply_auto_approve" json:"apply_auto_approve" mapstructure:"apply_auto_approve"`
	AppendUserAgent         string `yaml:"append_user_agent" json:"append_user_agent" mapstructure:"append_user_agent"`
	DeployRunInit           bool   `yaml:"deploy_run_init" json:"deploy_run_init" mapstructure:"deploy_run_init"`
	InitRunReconfigure      bool   `yaml:"init_run_reconfigure" json:"init_run_reconfigure" mapstructure:"init_run_reconfigure" jsonschema_extras:"deprecated=true,x-atmos-replacement=components.terraform.init.reconfigure (false maps to never; true maps to auto)"`
	AutoGenerateBackendFile bool   `yaml:"auto_generate_backend_file" json:"auto_generate_backend_file" mapstructure:"auto_generate_backend_file"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// (e.g., .tf, .json, .yaml) during Terraform operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool          `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
	WorkspacesEnabled *bool         `yaml:"workspaces_enabled,omitempty" json:"workspaces_enabled,omitempty" mapstructure:"workspaces_enabled"`
	Command           string        `yaml:"command" json:"command" mapstructure:"command"`
	Shell             ShellConfig   `yaml:"shell" json:"shell" mapstructure:"shell"`
	Init              TerraformInit `yaml:"init" json:"init" mapstructure:"init"`
	// Mocks configures how `--use-mocks` resolves Terraform state/output lookups against a
	// component's literal `mocks` map.
	Mocks TerraformMocks `yaml:"mocks,omitempty" json:"mocks,omitempty" mapstructure:"mocks"`
	Plan  TerraformPlan  `yaml:"plan" json:"plan" mapstructure:"plan"`
	// PlanDiff configures exclusions shared by plan-diff and deployment plan verification.
	PlanDiff TerraformPlanDiff `yaml:"plan_diff,omitempty" json:"plan_diff,omitempty" mapstructure:"plan_diff"`
	// Lint configures the built-in `atmos terraform lint` command.
	// A configured config path is used when a component does not provide its own
	// .tflint.hcl file.
	Lint      TerraformLint   `yaml:"lint,omitempty" json:"lint,omitempty" mapstructure:"lint"`
	Planfiles PlanfilesConfig `yaml:"planfiles,omitempty" json:"planfiles,omitempty" mapstructure:"planfiles"`
	// PluginCache enables automatic Terraform provider plugin caching.
	// When true, Atmos sets TF_PLUGIN_CACHE_DIR to XDG cache or PluginCacheDir.
	// Default: true.
	PluginCache bool `yaml:"plugin_cache" json:"plugin_cache" mapstructure:"plugin_cache"`
	// PluginCacheDir is an optional custom path for the plugin cache.
	// If empty and PluginCache is true, uses XDG cache: ~/.cache/atmos/terraform/plugins.
	PluginCacheDir string      `yaml:"plugin_cache_dir,omitempty" json:"plugin_cache_dir,omitempty" mapstructure:"plugin_cache_dir"`
	UI             TerraformUI `yaml:"ui" json:"ui" mapstructure:"ui"`
	// AutoProvisionWorkdirForOutputs controls whether Atmos automatically provisions
	// JIT working directories before running terraform output.
	// When true (default), output fetching transparently provisions the workdir
	// if provision.workdir.enabled is set on the referenced component.
	AutoProvisionWorkdirForOutputs bool `yaml:"auto_provision_workdir_for_outputs" json:"auto_provision_workdir_for_outputs" mapstructure:"auto_provision_workdir_for_outputs"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	// CI holds terraform-specific CI configuration (e.g., exit code mapping).
	// Only active when the global ci.enabled is true.
	CI TerraformCI `yaml:"ci,omitempty" json:"ci,omitempty" mapstructure:"ci"`
	// Workspace holds workspace-related configuration for backend key generation.
	Workspace WorkspaceConfig `yaml:"workspace,omitempty" json:"workspace,omitempty" mapstructure:"workspace"`
	// RC holds Terraform CLI configuration (.terraformrc) that Atmos renders and
	// exposes to the terraform/tofu subprocess via TF_CLI_CONFIG_FILE. Disabled by default.
	RC *TerraformRCConfig `yaml:"rc,omitempty" json:"rc,omitempty" mapstructure:"rc"`
	// Cache holds the Terraform registry cache configuration (provider + module
	// caching via an ephemeral network-mirror proxy). Disabled by default.
	Cache *TerraformCacheConfig `yaml:"cache,omitempty" json:"cache,omitempty" mapstructure:"cache"`
	// Platforms lists the target platforms a project builds for, as <os>_<arch>
	// (e.g. linux_amd64, darwin_arm64). It is consumed by `atmos terraform cache
	// mirror` (eager multi-platform pre-seeding) and by the automatic post-init
	// `providers lock` that keeps .terraform.lock.hcl complete across platforms.
	// Empty defaults to the current host platform.
	Platforms []string `yaml:"platforms,omitempty" json:"platforms,omitempty" mapstructure:"platforms"`
	// Flags holds fleet-wide default values for terraform CLI execution flags
	// (e.g. -lock-timeout, -parallelism). Overridable per stack via the
	// root-level `terraform: flags:` block, and per component via a
	// component's own `flags:` block. An explicit CLI-typed compat flag
	// (e.g. `-lock-timeout=5m` typed on the command line) always wins.
	Flags TerraformFlags `yaml:"flags,omitempty" json:"flags,omitempty" mapstructure:"flags"`
}

// TerraformFlags holds default values for terraform CLI execution flags
// (lock/concurrency/output tuning). Settable globally under
// components.terraform.flags in atmos.yaml, per stack under a root-level
// terraform.flags block, and per component under a component's flags block
// (field-level override, highest-precedence layer below an explicit
// CLI-typed compat flag).
//
// Lock and Refresh are *bool (not bool) because terraform's own default for
// both is true — a plain bool can't distinguish "not configured" from
// "explicitly set to false" and would silently inject -lock=false /
// -refresh=false for everyone who never touched the setting. Parallelism is
// *int for the same reason (terraform's default is 10, not 0).
// CompactWarnings' terraform default is already false, so a plain bool is
// unambiguous.
type TerraformFlags struct {
	// LockTimeout is the default value for terraform's -lock-timeout flag
	// (e.g. "30s", "5m"). Empty means unset — terraform's own 0s default
	// applies. Validated with time.ParseDuration at injection time.
	LockTimeout string `yaml:"lock_timeout,omitempty" json:"lock_timeout,omitempty" mapstructure:"lock_timeout"`
	// Lock is the default value for terraform's -lock flag. nil means unset.
	Lock *bool `yaml:"lock,omitempty" json:"lock,omitempty" mapstructure:"lock"`
	// Parallelism is the default value for terraform's -parallelism flag. nil means unset.
	Parallelism *int `yaml:"parallelism,omitempty" json:"parallelism,omitempty" mapstructure:"parallelism"`
	// Refresh is the default value for terraform's -refresh flag. nil means unset.
	// Not applied to `apply <planfile>` — terraform rejects -refresh when
	// applying a saved plan.
	Refresh *bool `yaml:"refresh,omitempty" json:"refresh,omitempty" mapstructure:"refresh"`
	// CompactWarnings is the default value for terraform's -compact-warnings flag.
	CompactWarnings bool `yaml:"compact_warnings,omitempty" json:"compact_warnings,omitempty" mapstructure:"compact_warnings"`
}

// TerraformUI contains streaming UI configuration.
type TerraformUI struct {
	// Enabled enables the streaming TUI mode for plan/apply/destroy/init/refresh commands.
	// When enabled, terraform output is streamed in real-time with a progress display.
	Enabled bool `yaml:"enabled" json:"enabled" mapstructure:"enabled"`

	// Compact controls line padding between resource branches.
	// true (default) = no blank lines, false = add blank lines for readability.
	Compact *bool `yaml:"compact" json:"compact" mapstructure:"compact"`

	// ShowAttributeBar controls the vertical "quote" line for attribute content.
	// true = show ┃ bar alongside attributes, false (default) = clean indentation only.
	ShowAttributeBar *bool `yaml:"show_attribute_bar" json:"show_attribute_bar" mapstructure:"show_attribute_bar"`

	// MaxLines controls collapsing large JSON values in attribute rendering.
	// 0 (default) = show all lines like Terraform, >0 = collapse after N lines.
	MaxLines int `yaml:"max_lines" json:"max_lines" mapstructure:"max_lines" jsonschema:"minimum=0"`
}

// TerraformLint configures TFLint for Terraform components. Config may be an
// absolute path or a path relative to the Atmos base path.
type TerraformLint struct {
	Config string `yaml:"config,omitempty" json:"config,omitempty" mapstructure:"config"`
	// ErrorMode is the project-wide default for `atmos terraform lint`'s `--error-mode` flag:
	// how to handle a recoverable per-value YAML function error (e.g. a Terraform backend that
	// has not been provisioned yet) or a component-specific auth failure encountered while
	// discovering lint targets. Values: "strict", "warn" (default), "silent". An explicit
	// --error-mode flag or ATMOS_TERRAFORM_LINT_ERROR_MODE env var overrides this.
	ErrorMode string `yaml:"error_mode,omitempty" json:"error_mode,omitempty" mapstructure:"error_mode"`
}

// TerraformRCConfig is a near-opaque passthrough rendered into Terraform's native
// CLI configuration (HCL). Only `enabled` is typed; all remaining keys are captured
// verbatim in Config and rendered as CLI-config directives (provider_installation,
// host, credentials, plugin_cache_dir, ...), so new directives require no Atmos
// schema change.
type TerraformRCConfig struct {
	// Enabled turns on rendering of the CLI configuration. Defaults to false.
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	// Config captures all remaining keys verbatim (provider_installation, host, ...).
	Config map[string]any `yaml:",inline" json:",inline" mapstructure:",remain"`
}

// TerraformCacheConfig configures the Terraform registry cache. The cache is
// execution-environment (runner) configuration — where/how a machine caches
// registry content — not stack data.
type TerraformCacheConfig struct {
	// Enabled turns on the registry cache. Defaults to false.
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	// Location is the cache root. Defaults to the XDG cache directory
	// (~/.cache/atmos or $XDG_CACHE_HOME/atmos) under terraform/registry.
	Location string `yaml:"location,omitempty" json:"location,omitempty" mapstructure:"location"`
	// Backend selects the storage backend. filesystem (default) in V1.
	Backend TerraformCacheBackend `yaml:"backend,omitempty" json:"backend,omitempty" mapstructure:"backend"`
	// MetadataTTL is the time-to-live for registry metadata. Defaults to 24h.
	MetadataTTL string `yaml:"metadata_ttl,omitempty" json:"metadata_ttl,omitempty" mapstructure:"metadata_ttl"`
	// StaleWhileRevalidate is the window during which stale metadata may be served
	// while revalidating in the background. Defaults to 168h.
	StaleWhileRevalidate string `yaml:"stale_while_revalidate,omitempty" json:"stale_while_revalidate,omitempty" mapstructure:"stale_while_revalidate"`
	// Mirror configures eager multi-platform pre-seeding via `atmos terraform cache
	// mirror` (which wraps `terraform/tofu providers mirror`). When omitted, mirror
	// defaults to the current host platform.
	Mirror *TerraformCacheMirror `yaml:"mirror,omitempty" json:"mirror,omitempty" mapstructure:"mirror"`
}

// TerraformCacheBackend selects and configures the cache storage backend.
type TerraformCacheBackend struct {
	// Type is the storage backend: filesystem (default, maps to artifact local/dir).
	Type string `yaml:"type,omitempty" json:"type,omitempty" mapstructure:"type"`
	// Options carries backend-specific configuration.
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty" mapstructure:"options"`
}

// TerraformCacheMirror configures eager, multi-platform pre-seeding of the cache
// using `terraform/tofu providers mirror`. The mirror writes the canonical
// filesystem_mirror layout the lazy proxy already serves, so the same cache
// directory works lazily (proxy), eagerly (mirror), and offline (filesystem_mirror).
//
// The target platforms live at components.terraform.platforms (a project-level
// property shared with the automatic post-init `providers lock`), not here.
type TerraformCacheMirror struct {
	// Enabled expresses fleet pre-seeding policy; the `cache mirror` command runs
	// regardless of this value. Defaults to false.
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
}

// WorkspaceConfig holds workspace-related configuration.
type WorkspaceConfig struct {
	// PrefixSeparator controls how '/' in component names is handled when
	// auto-generating backend key prefixes (workspace_key_prefix for S3,
	// prefix for GCS, key for Azure).
	//
	// "-" (default): Replace '/' with '-' → services/consul becomes services-consul.
	// "/": Preserve '/' as-is → services/consul stays services/consul.
	PrefixSeparator string `yaml:"prefix_separator,omitempty" json:"prefix_separator,omitempty" mapstructure:"prefix_separator"`
}

// TerraformCI holds CI-specific configuration for terraform components.
type TerraformCI struct {
	// ExitCodes maps terraform exit codes to success/failure for CI runners.
	// When a code maps to true, Atmos exits 0 (success). When false or unmapped,
	// the original exit code is preserved. Only active when global ci.enabled is true.
	ExitCodes map[int]bool `yaml:"exit_codes,omitempty" json:"exit_codes,omitempty" mapstructure:"exit_codes"`
}

// TerraformInit configures the `terraform init` that Atmos runs before other
// terraform subcommands (and while resolving !terraform.output).
type TerraformInit struct {
	PassVars bool `yaml:"pass_vars" json:"pass_vars" mapstructure:"pass_vars"`
	// Mode controls whether Atmos runs `terraform init` before a subcommand:
	// `auto` (default since 2026-09-12; a project pinned to an earlier edition gets `always`
	// restored) skips it when the init fingerprint recorded after the last successful init is
	// unchanged, `always` runs it on every invocation, and `never` never runs it (the same as
	// `--skip-init`).
	Mode TerraformInitMode `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	// Reconfigure controls when `-reconfigure` is added to `terraform init`:
	// `auto` (default) adds it only when the backend configuration changed since
	// the last init, `always` adds it on every init, and `never` never adds it.
	// Takes precedence over the deprecated `init_run_reconfigure`. Unlike Mode/Upgrade, this
	// default is NOT edition-pin-protected (see EffectiveInitReconfigure's doc comment): its
	// legacy-boolean fallback makes the standard journal mechanism unsafe to apply here.
	Reconfigure TerraformInitReconfigure `yaml:"reconfigure,omitempty" json:"reconfigure,omitempty" mapstructure:"reconfigure"`
	// Upgrade controls when `-upgrade` is added to `terraform init`: `auto` (default since
	// 2026-09-12; a project pinned to an earlier edition gets `never` restored) adds it only
	// when terraform/tofu reports that an upgrade is required, `always` adds it on every init,
	// and `never` never adds it.
	Upgrade TerraformInitUpgrade `yaml:"upgrade,omitempty" json:"upgrade,omitempty" mapstructure:"upgrade"`
}

// TerraformMocks configures component mock resolution for `--use-mocks`.
type TerraformMocks struct {
	// Mode controls how `--use-mocks` resolves a lookup: `fallback` (default since 2026-10-01;
	// a project pinned to an earlier edition gets `always` restored) uses the real value when
	// it exists and the component mock only when the state is not provisioned or the output is
	// missing, and `always` resolves every lookup from the mocks without reading real state.
	Mode TerraformMocksMode `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode" jsonschema:"enum=,enum=fallback,enum=always"`
}

// TerraformMocksMode controls how component mocks are resolved when `--use-mocks` is set.
type TerraformMocksMode string

const (
	// TerraformMocksModeFallback uses real state when it exists and mocks only on a recoverable miss.
	TerraformMocksModeFallback TerraformMocksMode = "fallback"
	// TerraformMocksModeAlways resolves every lookup from mocks and never reads real state.
	TerraformMocksModeAlways TerraformMocksMode = "always"
)

// IsValid reports whether the mode is empty (unset) or one of the known values.
func (m TerraformMocksMode) IsValid() bool {
	switch m {
	case "", TerraformMocksModeFallback, TerraformMocksModeAlways:
		return true
	default:
		return false
	}
}

// EffectiveMocksMode returns the configured mocks mode, defaulting to fallback when unset.
//
// For any config loaded through LoadConfig, "unset" is resolved by Viper's defaults layer
// (pkg/config/load.go's setDefaultConfiguration sets "fallback") before this method ever sees
// it, with a project pinned to an edition before 2026-10-01 getting "always" restored instead
// (see pkg/edition/journal.go). The literal "fallback" below only matters for a Terraform
// struct built directly in Go, bypassing config loading entirely.
func (t *Terraform) EffectiveMocksMode() TerraformMocksMode {
	if t.Mocks.Mode == "" {
		return TerraformMocksModeFallback
	}
	return t.Mocks.Mode
}

// TerraformInitMode controls whether Atmos runs `terraform init` before a subcommand.
type TerraformInitMode string

const (
	// TerraformInitModeAuto runs init only when the recorded init fingerprint is stale or missing.
	TerraformInitModeAuto TerraformInitMode = "auto"
	// TerraformInitModeAlways runs init before every subcommand.
	TerraformInitModeAlways TerraformInitMode = "always"
	// TerraformInitModeNever never runs init implicitly.
	TerraformInitModeNever TerraformInitMode = "never"
)

// IsValid reports whether the mode is empty (unset) or one of the known values.
func (m TerraformInitMode) IsValid() bool {
	switch m {
	case "", TerraformInitModeAuto, TerraformInitModeAlways, TerraformInitModeNever:
		return true
	default:
		return false
	}
}

// TerraformInitReconfigure controls when `-reconfigure` is passed to `terraform init`.
type TerraformInitReconfigure string

const (
	// TerraformInitReconfigureAuto adds -reconfigure only when the backend configuration changed.
	TerraformInitReconfigureAuto TerraformInitReconfigure = "auto"
	// TerraformInitReconfigureAlways adds -reconfigure to every init.
	TerraformInitReconfigureAlways TerraformInitReconfigure = "always"
	// TerraformInitReconfigureNever never adds -reconfigure.
	TerraformInitReconfigureNever TerraformInitReconfigure = "never"
)

// IsValid reports whether the value is empty (unset) or one of the known values.
func (r TerraformInitReconfigure) IsValid() bool {
	switch r {
	case "", TerraformInitReconfigureAuto, TerraformInitReconfigureAlways, TerraformInitReconfigureNever:
		return true
	default:
		return false
	}
}

// TerraformInitUpgrade controls when `-upgrade` is passed to `terraform init`.
type TerraformInitUpgrade string

const (
	// TerraformInitUpgradeAuto adds -upgrade only when terraform/tofu reports it is required.
	TerraformInitUpgradeAuto TerraformInitUpgrade = "auto"
	// TerraformInitUpgradeAlways adds -upgrade to every init.
	TerraformInitUpgradeAlways TerraformInitUpgrade = "always"
	// TerraformInitUpgradeNever never adds -upgrade.
	TerraformInitUpgradeNever TerraformInitUpgrade = "never"
)

// IsValid reports whether the value is empty (unset) or one of the known values.
func (u TerraformInitUpgrade) IsValid() bool {
	switch u {
	case "", TerraformInitUpgradeAuto, TerraformInitUpgradeAlways, TerraformInitUpgradeNever:
		return true
	default:
		return false
	}
}

// EffectiveInitMode returns the configured init mode, defaulting to auto when unset.
//
// For any config loaded through LoadConfig, "unset" is resolved by Viper's defaults layer
// (pkg/config/load.go's setDefaultConfiguration sets "auto") before this method ever sees it,
// with a project pinned to an edition before 2026-09-12 getting "always" restored instead --
// byte-for-byte the unconditional-init behavior Atmos always had before this key existed (see
// pkg/edition/journal.go and docs/prd/editions.md's Roadmap). The literal "auto" fallback below
// only matters for a Terraform struct built directly in Go, bypassing config loading entirely.
func (t *Terraform) EffectiveInitMode() TerraformInitMode {
	if t.Init.Mode == "" {
		return TerraformInitModeAuto
	}
	return t.Init.Mode
}

// EffectiveInitReconfigure resolves the reconfigure policy: an explicit
// `init.reconfigure` wins; otherwise the deprecated `init_run_reconfigure: false`
// maps to never, and anything else (including the legacy default true) maps to auto.
//
// Unlike EffectiveInitMode/EffectiveInitUpgrade, this default is deliberately NOT given a Viper
// SetDefault in pkg/config/load.go, nor a literal default in pkg/config/default.go's
// defaultCliConfig (used only when no atmos.yaml is found at all), so it stays
// edition-pin-unaware: t.Init.Reconfigure must remain genuinely empty ("") when the user hasn't
// set it explicitly, or this method's legacy fallback below (deprecated init_run_reconfigure)
// would never run, silently breaking init_run_reconfigure: false's "never" mapping for any
// project that set it. The
// init_run_reconfigure: true -> auto reinterpretation this creates for anyone who never
// migrates is a real, undocumented-by-editions default-behavior change -- it's the
// KindBehavior gap tracked in docs/prd/editions.md's Roadmap (reinterpreting what an existing
// stored value means, not changing a default the journal can overlay), not something this
// method can route around given the legacy field it must keep honoring.
func (t *Terraform) EffectiveInitReconfigure() TerraformInitReconfigure {
	if t.Init.Reconfigure != "" {
		return t.Init.Reconfigure
	}
	if !t.InitRunReconfigure {
		return TerraformInitReconfigureNever
	}
	return TerraformInitReconfigureAuto
}

// OverrideInitRunReconfigure applies the deprecated boolean `init_run_reconfigure` from a source
// that outranks configuration -- the ATMOS_COMPONENTS_TERRAFORM_INIT_RUN_RECONFIGURE environment
// variable or the --init-run-reconfigure flag (CLI > ENV > config). It records the legacy field and
// also sets the effective policy (false maps to never, true to auto, the same mapping as
// EffectiveInitReconfigure) so the override beats an explicit `init.reconfigure` from configuration.
//
// Callers must apply the newer init.reconfigure env var / flag AFTER this one at the same
// precedence level so the newer, explicit setting wins when both are given.
func (t *Terraform) OverrideInitRunReconfigure(value bool) {
	t.InitRunReconfigure = value
	if value {
		t.Init.Reconfigure = TerraformInitReconfigureAuto
		return
	}
	t.Init.Reconfigure = TerraformInitReconfigureNever
}

// EffectiveInitUpgrade returns the configured upgrade policy, defaulting to auto when unset.
//
// For any config loaded through LoadConfig, "unset" is resolved by Viper's defaults layer
// (pkg/config/load.go's setDefaultConfiguration sets "auto") before this method ever sees it,
// with a project pinned to an edition before 2026-09-12 getting "never" restored instead (see
// pkg/edition/journal.go and docs/prd/editions.md's Roadmap for why this key -- unlike
// init.mode/init.reconfigure, which only make an already-unconditional prior behavior conditional
// -- needed a journal entry despite being a brand-new key: Atmos never passed -upgrade
// automatically before this setting existed, so an unpinned/pre-release project must not inherit
// the new automatic behavior without having agreed to it). The literal "auto" fallback below only
// matters for a Terraform struct built directly in Go, bypassing config loading entirely.
func (t *Terraform) EffectiveInitUpgrade() TerraformInitUpgrade {
	if t.Init.Upgrade == "" {
		return TerraformInitUpgradeAuto
	}
	return t.Init.Upgrade
}

type TerraformPlan struct {
	SkipPlanfile bool `yaml:"skip_planfile" json:"skip_planfile" mapstructure:"skip_planfile"`
}

// PlanfilesConfig contains configuration for planfile storage backends.
//
// The storage key layout is intentionally not configurable: stored plans are always keyed
// `{stack}/{component}/{sha}.tfplan.tar`. Listing (S3 prefix queries), source-tree
// references (`tree-` keys), and the `atmos terraform planfile` commands all rely on that shape.
type PlanfilesConfig struct {
	Default  string                       `yaml:"default" json:"default" mapstructure:"default"`
	Priority []string                     `yaml:"priority,omitempty" json:"priority,omitempty" mapstructure:"priority"`
	Stores   map[string]PlanfileStoreSpec `yaml:"stores,omitempty" json:"stores,omitempty" mapstructure:"stores"`
	// Verify controls drift verification of the stored planfile on `deploy`.
	// One of: fail | warn | off. Empty means unset (defaults to fail under CI
	// when planfile storage is configured, otherwise off).
	Verify PlanfileVerifyMode `yaml:"verify,omitempty" json:"verify,omitempty" mapstructure:"verify"`
	// Required controls whether a stored planfile must exist to verify against on
	// `deploy` (distinct from Verify, which governs the drift comparison when a
	// stored plan exists). A nil pointer means unset: required tracks verify
	// strictness (true when verification resolves to fail, e.g. under CI with
	// storage configured), so a fail-by-default deploy fails loudly rather than
	// silently applying an unverified fresh plan. true requires a stored plan;
	// false applies a fresh plan when none is found. It only applies when
	// verification is active (verify is not off).
	Required *bool `yaml:"required,omitempty" json:"required,omitempty" mapstructure:"required"`
}

// PlanfileVerifyMode controls how `atmos terraform deploy` reacts when the
// stored planfile drifts from a freshly generated plan.
type PlanfileVerifyMode string

const (
	// PlanfileVerifyFail fails the deploy when the stored plan drifts from a fresh plan.
	PlanfileVerifyFail PlanfileVerifyMode = "fail"
	// PlanfileVerifyWarn logs a warning on drift but proceeds with the deploy.
	PlanfileVerifyWarn PlanfileVerifyMode = "warn"
	// PlanfileVerifyOff disables verification (and skips the stored-plan download).
	PlanfileVerifyOff PlanfileVerifyMode = "off"
)

// IsValid reports whether the mode is empty (unset) or one of the known values.
func (m PlanfileVerifyMode) IsValid() bool {
	switch m {
	case "", PlanfileVerifyFail, PlanfileVerifyWarn, PlanfileVerifyOff:
		return true
	default:
		return false
	}
}

// PlanfileStoreSpec defines a planfile storage backend.
type PlanfileStoreSpec struct {
	Type    string         `yaml:"type" json:"type" mapstructure:"type"`
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty" mapstructure:"options"`
	// Identity optionally names the Atmos auth identity the store uses to
	// authenticate (resolved via `auth.identities`), independent of the
	// component's active identity. When empty, the store inherits the
	// component's identity (the prior behavior). This lets a multi-cloud setup
	// store planfiles in, say, an AWS S3 bucket while the component itself
	// authenticates with a non-AWS identity.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

type ShellConfig struct {
	Prompt string `yaml:"prompt" json:"prompt" mapstructure:"prompt"`
}

// TerraformPlanCIResultHandler receives the complete result set for one
// graph-backed Terraform run and can emit CI artifacts after scheduling has
// fully completed.
type TerraformPlanCIResultHandler interface {
	HandleTerraformPlanCIResults(TerraformPlanCIResultSet) error
}

// TerraformPlanCIBeforeHandler receives the resolved, filtered node list for
// one graph-backed Terraform run before the scheduler starts, so CI can
// create one real pending check-run per component up front — the before-side
// counterpart to TerraformPlanCIResultHandler.
type TerraformPlanCIBeforeHandler interface {
	HandleTerraformPlanCIBefore(TerraformPlanCIPendingSet) error
}

// TerraformPlanCIPendingSet contains the resolved node list for one
// graph-backed Terraform run before execution starts.
type TerraformPlanCIPendingSet struct {
	Command string
	Nodes   []TerraformPlanCIPendingNode
}

// TerraformPlanCIPendingNode identifies one component about to run.
// Deliberately carries no result data since nothing has executed yet.
type TerraformPlanCIPendingNode struct {
	NodeID    string
	Stack     string
	Component string
}

// ComponentNodeHooks fires per-component lifecycle hooks (user-defined
// hooks.RunAll and CI hooks.RunCIHooks, before and after) around one
// component's execution during a multi-component/bulk run — Terraform
// (--all/--affected/--query/--components) — or around Helmfile's
// single-component execution. Implemented in cmd/terraform and cmd/helmfile
// respectively (both already depend on pkg/hooks) and injected via this
// interface so pkg/scheduler/adapters and internal/exec stay decoupled from
// pkg/hooks: pkg/hooks imports internal/exec, and internal/exec imports
// pkg/scheduler/adapters, so a direct import from pkg/scheduler/adapters (or
// internal/exec) to pkg/hooks would cycle.
type ComponentNodeHooks interface {
	// Before runs before-event hooks prior to one component's execution. A
	// non-nil error aborts that component's execution without ever running
	// it — mirroring how a failing before-hook in the single-component
	// Terraform path prevents Cobra's RunE from ever running. hooks.RunAll
	// already resolves each hook's on_failure mode internally
	// (applyOnFailure): on_failure: warn/ignore already returns nil from
	// RunAll, so most hook failures never reach here — a non-nil return
	// specifically means on_failure: fail.
	Before(ctx context.Context, info *ConfigAndStacksInfo) error

	// After runs after-event hooks following one component's execution,
	// including an executor error. It is not called when Before aborts
	// execution. A non-nil return (again, only possible for on_failure: fail)
	// must be treated as this component's execution failing, matching
	// single-component Terraform behavior where an after-hook failure fails
	// the command.
	After(ctx context.Context, info *ConfigAndStacksInfo, output string, execErr error) error
}

// ComponentNodeHookWriters contains the output streams for a component node.
type ComponentNodeHookWriters struct {
	Stdout io.Writer
	Stderr io.Writer
}

// ComponentNodeHooksWithOutput is implemented by node hooks that can direct
// subprocess output through component-specific serialized writers.
type ComponentNodeHooksWithOutput interface {
	ComponentNodeHooks

	BeforeWithWriters(ctx context.Context, info *ConfigAndStacksInfo, writers ComponentNodeHookWriters) error
	AfterWithWriters(ctx context.Context, info *ConfigAndStacksInfo, output string, execErr error, writers ComponentNodeHookWriters) error
}

// ComponentNodeHooksWithPreparation supports before-hooks that need the actual
// execution directory. Terraform calls BeforePrepared after source/workdir
// provisioning, before running Terraform (including implicit init). Test hooks
// run before authentication to bootstrap fixtures; other commands run them after
// authentication and config generation. Implementations defer their hooks from Before
// to this callback. A failure prevents the Terraform command from running.
type ComponentNodeHooksWithPreparation interface {
	ComponentNodeHooks
	// NeedsPreAuth reports whether test fixtures must run before authentication.
	// A test component without user hooks keeps normal authenticated provisioning.
	NeedsPreAuth(atmosConfig *AtmosConfiguration, info *ConfigAndStacksInfo) (bool, error)
	BeforePrepared(ctx context.Context, atmosConfig *AtmosConfiguration, info *ConfigAndStacksInfo, writers ComponentNodeHookWriters) error
}

// TerraformPlanCIResultSet contains deterministic per-node Terraform results
// for CI rendering.
type TerraformPlanCIResultSet struct {
	Command string
	Results []TerraformPlanCIResult
}

// TerraformPlanCIResult contains the scheduler and Terraform output details
// needed to render CI artifacts for one Terraform component.
type TerraformPlanCIResult struct {
	NodeID     string
	Stack      string
	Component  string
	Status     string
	Processed  bool
	Changed    bool
	ExitCode   int
	Output     string
	LogFiles   map[string]string
	StartedAt  time.Time
	FinishedAt time.Time
	DurationMS int64
	Error      string
}

// HelmCIResultSet contains deterministic per-node Helm results for one
// graph-backed plan or apply run.
type HelmCIResultSet struct {
	Command string
	Results []HelmCIResult
}

// HelmCIResult contains the execution outcome and structured Helm summary for
// one component in a graph-backed run.
type HelmCIResult struct {
	NodeID     string
	Stack      string
	Component  string
	Status     string
	Processed  bool
	ExitCode   int
	Summary    map[string]any
	StartedAt  time.Time
	FinishedAt time.Time
	DurationMS int64
	Error      string
}

// KubernetesCIResult contains the compact result data rendered into native CI
// job summaries for one Kubernetes component command.
type KubernetesCIResult struct {
	Stack        string
	Component    string
	Command      string
	ExitCode     int
	Error        string
	ObjectsTotal int
	Actions      []KubernetesObjectCIResult
	ActionCounts map[string]int
}

// KubernetesObjectCIResult contains one Kubernetes object action row.
type KubernetesObjectCIResult struct {
	Action    string
	Resource  string
	Namespace string
	Name      string
	// Diff holds the unified diff for this object (plan/diff only). Empty for
	// no-change objects, Secret objects (deliberately omitted), and operations
	// that do not produce a diff.
	Diff string
}

// CloudFormationCIResult contains the compact result data rendered into native CI
// job summaries for one CloudFormation component command.
type CloudFormationCIResult struct {
	Stack           string
	Component       string
	Command         string
	StackName       string
	ExitCode        int
	Error           string
	ChangeSetName   string
	ResourceChanges int
	DriftStatus     string
	DriftedCount    int
	// FailOnDrift records that `drift detect` ran with --fail-on-drift, so the
	// summary's reproduce command can include it.
	FailOnDrift bool
	// NoOp is true when the changeset reported no changes (diff/apply).
	NoOp bool
	// HasChanges is true when a diff/apply changeset contains changes. It is
	// false when the changeset was a no-op or the operation produced none.
	HasChanges bool
	// StackStatus is the final stack status the operation observed (delete), when known.
	StackStatus string
	// Outputs holds the deployed stack's Outputs after apply, already masked for NoEcho
	// dependencies (the same values the `output` verb presents).
	Outputs map[string]string
}

// CIConfig contains CI/CD integration configuration.
// Uses provider-agnostic naming to support GitHub Actions, GitLab CI, and other providers.
type CIConfig struct {
	Enabled     bool                `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Output      CIOutputConfig      `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`
	Summary     CISummaryConfig     `yaml:"summary,omitempty" json:"summary,omitempty" mapstructure:"summary"`
	Annotations CIAnnotationsConfig `yaml:"annotations,omitempty" json:"annotations,omitempty" mapstructure:"annotations"`
	Results     CIResultsConfig     `yaml:"results,omitempty" json:"results,omitempty" mapstructure:"results"`
	Checks      CIChecksConfig      `yaml:"checks,omitempty" json:"checks,omitempty" mapstructure:"checks"`
	Comments    CICommentsConfig    `yaml:"comments,omitempty" json:"comments,omitempty" mapstructure:"comments"`
	Templates   CITemplatesConfig   `yaml:"templates,omitempty" json:"templates,omitempty" mapstructure:"templates"`
	Cache       CICacheConfig       `yaml:"cache,omitempty" json:"cache,omitempty" mapstructure:"cache"`
	Groups      CIGroupsConfig      `yaml:"groups,omitempty" json:"groups,omitempty" mapstructure:"groups"`
	// AllowUnsafeForkExecution opts out of both fork safety gates for
	// pull_request_target and workflow_run events: the clone gate that refuses
	// to check out untrusted fork content, and the posting gate that holds
	// comments, commit statuses, environment and path exports, and SARIF
	// uploads for a fork pull request. ATMOS_ALLOW_UNSAFE_FORK_EXECUTION sets
	// the same switch. Leave false unless a fork-facing workflow has a
	// documented reason to bypass it. See
	// docs/prd/native-ci/framework/fork-pr-trust-gate.md.
	AllowUnsafeForkExecution bool `yaml:"allow_unsafe_fork_execution,omitempty" json:"allow_unsafe_fork_execution,omitempty" mapstructure:"allow_unsafe_fork_execution"`
}

// CIGroupsConfig configures collapsible CI log groups. On GitHub Actions this
// emits the `::group::<name>` / `::endgroup::` workflow commands that fold a
// region of the run log into a named, expandable section.
//
// Mode selects the grouping granularity (mutually exclusive — CI providers do
// not support nested groups):
//
//   - "auto" (default when omitted): the finest granularity that applies to
//     each command — one group per workflow/custom-command step, and one group
//     per phase (init/plan/apply) of a terraform/helmfile/packer invocation.
//   - "invocation": one group around each whole top-level `atmos <command>`
//     run; finer step/phase grouping is suppressed.
//   - "off": no grouping.
//
// Effective only when the global ci.enabled is true and a grouping-capable CI
// provider is detected.
type CIGroupsConfig struct {
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
}

// CICacheConfig configures the CI build cache, which restores a well-known
// cache directory (the toolchain install path and anything else under the XDG
// cache root) at Atmos startup and saves it at exit, using the active CI
// provider's cache store (e.g. the GitHub Actions cache). All operations are
// no-ops when no cache-capable CI provider is detected (i.e. outside CI).
//
// A fixed set of Atmos's own auth session-cache subdirectories (AWS SSO
// tokens, Azure device-code tokens, AWS webflow refresh tokens, provisioned
// identity metadata) is always excluded from the cache, regardless of Paths.
// See docs/prd/native-ci/framework/ci-cache.md#default-excluded-auth-paths.
type CICacheConfig struct {
	// Enabled is the master switch for the CI cache (env: ATMOS_CI_CACHE_ENABLED).
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`

	// Auto controls automatic behavior: "off" (default), "restore", "save", or "both".
	// "restore" restores on startup; "save" saves on exit; "both" does both. The
	// explicit `atmos ci cache` subcommands are always available regardless.
	Auto string `yaml:"auto,omitempty" json:"auto,omitempty" mapstructure:"auto"`

	// Root overrides the well-known cache directory that is archived. Defaults
	// to the Atmos XDG cache directory (~/.cache/atmos), of which the toolchain
	// is a sub-path. Honors ATMOS_XDG_CACHE_HOME / XDG_CACHE_HOME when unset.
	Root string `yaml:"root,omitempty" json:"root,omitempty" mapstructure:"root"`

	// Paths are root-relative subpaths to include in the cache. Empty means the
	// entire root is cached.
	Paths []string `yaml:"paths,omitempty" json:"paths,omitempty" mapstructure:"paths"`

	// Key is the cache key. Supports Go templates with {{.OS}}, {{.Arch}} and a
	// hashFiles function. Defaults to a key derived from the toolchain lockfile
	// hash plus OS/arch when unset.
	Key string `yaml:"key,omitempty" json:"key,omitempty" mapstructure:"key"`

	// RestoreKeys are prefix fallbacks tried (in order) when the exact key is
	// absent, mirroring actions/cache restore-keys.
	RestoreKeys []string `yaml:"restore_keys,omitempty" json:"restore_keys,omitempty" mapstructure:"restore_keys"`

	// Compression selects the archive compression. Currently only "gzip" (the
	// default) is supported.
	Compression string `yaml:"compression,omitempty" json:"compression,omitempty" mapstructure:"compression"`
}

// CIOutputConfig configures CI output variables for downstream jobs.
// GitHub: $GITHUB_OUTPUT, GitLab: dotenv artifacts.
type CIOutputConfig struct {
	// Enabled controls whether output variables are written.
	// When nil (not set), defaults to true (enabled).
	// When explicitly set to false, output is disabled.
	Enabled   *bool    `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Variables []string `yaml:"variables,omitempty" json:"variables,omitempty" mapstructure:"variables"`
}

// CISummaryConfig configures CI job summary output.
// GitHub: $GITHUB_STEP_SUMMARY, GitLab: job artifacts.
type CISummaryConfig struct {
	// Enabled controls whether job summaries are written.
	// When nil (not set), defaults to true (enabled).
	// When explicitly set to false, summaries are disabled.
	Enabled  *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Template string `yaml:"template,omitempty" json:"template,omitempty" mapstructure:"template"`
}

// CIAnnotationsConfig configures inline annotations for scanner-hook findings.
// GitHub: workflow `::error`/`::warning` commands shown inline on the PR diff.
// This is the "non-CodeQL" path — it needs no GitHub Advanced Security.
//
// Enabled is *bool so callers can distinguish "unset" (nil, default applies)
// from explicit false. Default is true when omitted; effective only when the
// global ci.enabled is true.
type CIAnnotationsConfig struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
}

// CIResultsConfig configures uploading scanner-hook findings (SARIF) to the
// CI provider's security-findings store. GitHub: Code Scanning / the Security
// tab, which requires GitHub Advanced Security on private repos and a token
// with the `security_events` write scope.
//
// Enabled is *bool so callers can distinguish "unset" (nil, default applies)
// from explicit false. Default is false when omitted (opt-in, since it has
// side effects and extra requirements); effective only when ci.enabled is true.
type CIResultsConfig struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
}

// CIChecksConfig configures CI commit status checks.
// GitHub: Commit Status API, GitLab: Commit Status API.
type CIChecksConfig struct {
	// Enabled controls whether commit status checks are created.
	// When nil (not set), defaults to false (disabled) as checks require extra permissions.
	// When explicitly set to true, checks are enabled.
	Enabled       *bool                  `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	ContextPrefix string                 `yaml:"context_prefix,omitempty" json:"context_prefix,omitempty" mapstructure:"context_prefix"`
	Statuses      CIChecksStatusesConfig `yaml:"statuses,omitempty" json:"statuses,omitempty" mapstructure:"statuses"`
}

// CIChecksStatusesConfig configures which per-operation commit statuses are created.
// All fields default to true when nil (not set).
type CIChecksStatusesConfig struct {
	// Component controls the component-level status (e.g., atmos/plan/stack/component).
	Component *bool `yaml:"component,omitempty" json:"component,omitempty" mapstructure:"component"`

	// Add controls the per-operation add status (e.g., atmos/plan/stack/component/add).
	// Only created when resources to add > 0.
	Add *bool `yaml:"add,omitempty" json:"add,omitempty" mapstructure:"add"`

	// Change controls the per-operation change status (e.g., atmos/plan/stack/component/change).
	// Only created when resources to change > 0.
	Change *bool `yaml:"change,omitempty" json:"change,omitempty" mapstructure:"change"`

	// Destroy controls the per-operation destroy status (e.g., atmos/plan/stack/component/destroy).
	// Only created when resources to destroy > 0.
	Destroy *bool `yaml:"destroy,omitempty" json:"destroy,omitempty" mapstructure:"destroy"`
}

// CICommentsConfig configures PR/MR comment integration.
// GitHub: PR comments, GitLab: MR notes.
//
// Enabled is *bool so callers can distinguish "unset" (nil, default applies)
// from explicit false. Comments are opt-in: nil is treated as false (disabled);
// see `ci.CommentsEnabled`.
type CICommentsConfig struct {
	Enabled  *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Behavior string `yaml:"behavior,omitempty" json:"behavior,omitempty" mapstructure:"behavior" jsonschema:"enum=,enum=create,enum=update,enum=upsert"` // create, update, upsert
}

// CITemplatesConfig configures CI summary templates per component type.
type CITemplatesConfig struct {
	// BasePath is the base directory for custom templates.
	// Relative paths are resolved from atmos.yaml location.
	BasePath string `yaml:"base_path,omitempty" json:"base_path,omitempty" mapstructure:"base_path"`

	// Terraform contains template overrides for terraform commands.
	// Keys are command names (e.g., "plan", "apply"), values are template file paths.
	Terraform map[string]string `yaml:"terraform,omitempty" json:"terraform,omitempty" mapstructure:"terraform"`

	// Helm contains template overrides for native Helm commands.
	// Keys are command names (e.g., "diff", "apply"), values are template file paths.
	Helm map[string]string `yaml:"helm,omitempty" json:"helm,omitempty" mapstructure:"helm"`

	// Helmfile contains template overrides for helmfile commands.
	// Keys are command names (e.g., "diff", "apply"), values are template file paths.
	Helmfile map[string]string `yaml:"helmfile,omitempty" json:"helmfile,omitempty" mapstructure:"helmfile"`

	// Container maps a container operation name (`image`) to a template file name under base_path.
	Container map[string]string `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"`

	// Artifacts maps an artifact operation name (`summary` for the whole report frame, or an action
	// such as `publish`, `pull`, `copy`, `delete`, `sign`, `verify`, `inspect`, `show`, `list`, or
	// `search` for one operation's section) to a template file name under base_path. A configured
	// file that does not exist is an error; the built-in template is used only when the key is unset.
	Artifacts map[string]string `yaml:"artifacts,omitempty" json:"artifacts,omitempty" mapstructure:"artifacts"`
}

type Helmfile struct {
	BasePath              string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	UseEKS                bool   `yaml:"use_eks" json:"use_eks" mapstructure:"use_eks"`
	KubeconfigPath        string `yaml:"kubeconfig_path" json:"kubeconfig_path" mapstructure:"kubeconfig_path"`
	HelmAwsProfilePattern string `yaml:"helm_aws_profile_pattern" json:"helm_aws_profile_pattern" mapstructure:"helm_aws_profile_pattern" jsonschema_extras:"deprecated=true,x-atmos-replacement=--identity"`                    // Deprecated: use --identity flag instead.
	ClusterNamePattern    string `yaml:"cluster_name_pattern" json:"cluster_name_pattern" mapstructure:"cluster_name_pattern" jsonschema_extras:"deprecated=true,x-atmos-replacement=components.helmfile.cluster_name_template"` // Deprecated: use ClusterNameTemplate with Go template syntax.
	ClusterNameTemplate   string `yaml:"cluster_name_template" json:"cluster_name_template" mapstructure:"cluster_name_template"`
	ClusterName           string `yaml:"cluster_name" json:"cluster_name" mapstructure:"cluster_name"`
	Command               string `yaml:"command" json:"command" mapstructure:"command"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// during Helmfile operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	// Plugins lists Helm CLI plugins (e.g. helm-diff, helm-secrets) required by
	// helmfile components. Each entry is a compact spec: a short alias
	// (e.g. "diff@3.9.x"), an "owner/repo@version", or a full plugin URL.
	// Atmos installs them into a managed HELM_PLUGINS directory before invoking
	// the helmfile binary. Type-level defaults declared here inherit down to
	// component instances via normal stack deep-merge.
	Plugins []string `yaml:"plugins,omitempty" json:"plugins,omitempty" mapstructure:"plugins"`
}

type Packer struct {
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	Command  string `yaml:"command" json:"command" mapstructure:"command"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// during Packer operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
}

// Ansible defines configuration for Ansible components.
type Ansible struct {
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	Command  string `yaml:"command" json:"command" mapstructure:"command"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// during Ansible operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
}

// Kubernetes defines configuration for Kubernetes components.
type Kubernetes struct {
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	// Provider selects the SDK-backed renderer/loader. Supported values are kubectl and kustomize.
	Provider string `yaml:"provider" json:"provider" mapstructure:"provider"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// during Kubernetes operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
}

// HelmRepository describes an HTTP Helm chart repository.
type HelmRepository struct {
	Name                  string `yaml:"name" json:"name" mapstructure:"name"`
	URL                   string `yaml:"url" json:"url" mapstructure:"url"`
	Username              string `yaml:"username,omitempty" json:"username,omitempty" mapstructure:"username"`
	Password              string `yaml:"password,omitempty" json:"password,omitempty" mapstructure:"password"` // #nosec G117 -- Helm repository credentials are part of user configuration.
	PassCredentialsAll    bool   `yaml:"pass_credentials_all,omitempty" json:"pass_credentials_all,omitempty" mapstructure:"pass_credentials_all"`
	CertFile              string `yaml:"cert_file,omitempty" json:"cert_file,omitempty" mapstructure:"cert_file"`
	KeyFile               string `yaml:"key_file,omitempty" json:"key_file,omitempty" mapstructure:"key_file"`
	CAFile                string `yaml:"ca_file,omitempty" json:"ca_file,omitempty" mapstructure:"ca_file"`
	InsecureSkipTLSVerify bool   `yaml:"insecure_skip_tls_verify,omitempty" json:"insecure_skip_tls_verify,omitempty" mapstructure:"insecure_skip_tls_verify"`
}

// Helm defines configuration for native Helm components.
// Helm components render and deploy Helm charts (local, remote-repo, or OCI)
// using the Helm Go SDK, and can deliver rendered manifests to provision targets.
type Helm struct {
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	// AutoGenerateFiles enables automatic generation of auxiliary configuration files
	// during Helm operations when set to true.
	// Generated files are defined in the component's generate section.
	AutoGenerateFiles bool `yaml:"auto_generate_files" json:"auto_generate_files" mapstructure:"auto_generate_files"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	// Plugins lists Helm CLI plugins (e.g. helm-diff, helm-secrets) to install
	// into the managed HELM_PLUGINS directory. Each entry is a compact spec: a
	// short alias (e.g. "diff@3.9.x"), an "owner/repo@version", or a full plugin
	// URL. Native Helm SDK operations do not use plugins; these apply only to
	// helm-binary passthrough. Type-level defaults inherit down to instances via
	// normal stack deep-merge.
	Plugins []string `yaml:"plugins,omitempty" json:"plugins,omitempty" mapstructure:"plugins"`
	// Repositories lists reusable Helm chart repositories available to native
	// Helm components. Component-level repositories override entries by name.
	Repositories []HelmRepository `yaml:"repositories,omitempty" json:"repositories,omitempty" mapstructure:"repositories"`
}

// StackPolicy references a CloudFormation stack policy document.
type StackPolicy struct {
	// File is the path to the stack policy JSON document, relative to the component's base path.
	File string `yaml:"file,omitempty" json:"file,omitempty" mapstructure:"file"`
	// Body is an inline stack policy document, either a JSON string or a map serialized to JSON.
	// It is mutually exclusive with File and needs no component directory.
	Body any `yaml:"body,omitempty" json:"body,omitempty" mapstructure:"body" jsonschema:"oneof_type=string;object"`
}

// AwsCloudFormation defines configuration for native aws/cloudformation components.
// CloudFormation components deploy a stack-scoped CloudFormation stack directly through the
// AWS SDK for Go v2, with no external binary/toolchain dependency.
type AwsCloudFormation struct {
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	// Template is the path to the CloudFormation template, relative to the component's base path.
	Template string `yaml:"template,omitempty" json:"template,omitempty" mapstructure:"template"`
	// StackName is the explicit CloudFormation stack name (no legacy name-pattern interpolation).
	StackName string `yaml:"stack_name,omitempty" json:"stack_name,omitempty" mapstructure:"stack_name"`
	// Parameters are CloudFormation template parameters, normalized at the API boundary
	// (scalars stringified, lists comma-joined for List<Type>/CommaDelimitedList).
	Parameters map[string]any `yaml:"parameters,omitempty" json:"parameters,omitempty" mapstructure:"parameters"`
	// Capabilities are the acknowledged IAM capabilities (e.g. CAPABILITY_IAM, CAPABILITY_NAMED_IAM).
	Capabilities []string `yaml:"capabilities,omitempty" json:"capabilities,omitempty" mapstructure:"capabilities"`
	// Tags are applied to the CloudFormation stack.
	Tags map[string]string `yaml:"tags,omitempty" json:"tags,omitempty" mapstructure:"tags"`
	// StackPolicy protects specific resources from update during UpdateStack.
	StackPolicy *StackPolicy `yaml:"stack_policy,omitempty" json:"stack_policy,omitempty" mapstructure:"stack_policy"`
	// RoleArn is the IAM role CloudFormation assumes to deploy the stack.
	RoleArn string `yaml:"role_arn,omitempty" json:"role_arn,omitempty" mapstructure:"role_arn"`
	// NotificationArns are SNS topic ARNs CloudFormation publishes stack events to.
	NotificationArns []string `yaml:"notification_arns,omitempty" json:"notification_arns,omitempty" mapstructure:"notification_arns"`
	// DisableRollback prevents automatic rollback on stack creation failure.
	DisableRollback bool `yaml:"disable_rollback,omitempty" json:"disable_rollback,omitempty" mapstructure:"disable_rollback"`
	// TerminationProtection prevents the stack from being deleted; must be explicitly disabled before delete.
	TerminationProtection bool `yaml:"termination_protection,omitempty" json:"termination_protection,omitempty" mapstructure:"termination_protection"`
	// TimeoutInMinutes bounds how long stack creation may run before CloudFormation rolls back.
	TimeoutInMinutes int `yaml:"timeout_in_minutes,omitempty" json:"timeout_in_minutes,omitempty" mapstructure:"timeout_in_minutes"`
	// Source holds global source configuration defaults for JIT-vendored components.
	Source *SourceSettings `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
}

type Components struct {
	// Built-in component types (legacy - will migrate to plugin model in future phases).
	Terraform      Terraform                 `yaml:"terraform" json:"terraform" mapstructure:"terraform"`
	Helmfile       Helmfile                  `yaml:"helmfile" json:"helmfile" mapstructure:"helmfile"`
	Packer         Packer                    `yaml:"packer" json:"packer" mapstructure:"packer"`
	Ansible        Ansible                   `yaml:"ansible" json:"ansible" mapstructure:"ansible"`
	Kubernetes     Kubernetes                `yaml:"kubernetes" json:"kubernetes" mapstructure:"kubernetes"`
	Helm           Helm                      `yaml:"helm" json:"helm" mapstructure:"helm"`
	Container      ContainerComponentsConfig `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"`
	CloudFormation AwsCloudFormation         `yaml:"aws/cloudformation" json:"aws/cloudformation" mapstructure:"aws/cloudformation"`

	// List configuration for component listing.
	List ListConfig `yaml:"list,omitempty" json:"list,omitempty" mapstructure:"list"`

	// Dynamic plugin component types.
	// Uses mapstructure:",remain" to capture all unmapped fields from the YAML/JSON.
	// This allows new component types (like mock, pulumi, cdk) to be added without schema changes.
	Plugins map[string]any `yaml:",inline" json:",inline" mapstructure:",remain"`
}

// GetComponentConfig retrieves configuration for any component type.
// It first checks built-in types (terraform, helmfile, packer) for type-safe access,
// then falls back to the Plugins map for dynamic component types.
//
// Returns the configuration and true if found, nil and false otherwise.
func (c *Components) GetComponentConfig(componentType string) (any, bool) {
	if config, ok := c.builtinComponentConfig(componentType); ok {
		return config, true
	}

	// Check plugin types.
	if config, ok := c.Plugins[componentType]; ok {
		return config, true
	}
	return nil, false
}

// builtinComponentConfig returns the type-safe configuration for built-in component types.
func (c *Components) builtinComponentConfig(componentType string) (any, bool) {
	switch componentType {
	case "terraform":
		return c.Terraform, true
	case "helmfile":
		return c.Helmfile, true
	case "packer":
		return c.Packer, true
	case "ansible":
		return c.Ansible, true
	case "kubernetes":
		return c.Kubernetes, true
	case "helm":
		return c.Helm, true
	case "container":
		return c.Container, true
	case "aws/cloudformation":
		return c.CloudFormation, true
	default:
		return nil, false
	}
}

type Stacks struct {
	BasePath      string        `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	IncludedPaths []string      `yaml:"included_paths" json:"included_paths" mapstructure:"included_paths"`
	ExcludedPaths []string      `yaml:"excluded_paths" json:"excluded_paths" mapstructure:"excluded_paths"`
	NamePattern   string        `yaml:"name_pattern" json:"name_pattern" mapstructure:"name_pattern" jsonschema_extras:"deprecated=true,x-atmos-replacement=stacks.name_template"`
	NameTemplate  string        `yaml:"name_template" json:"name_template" mapstructure:"name_template"`
	List          ListConfig    `yaml:"list,omitempty" json:"list,omitempty" mapstructure:"list"`
	Inherit       StacksInherit `yaml:"inherit,omitempty" json:"inherit,omitempty" mapstructure:"inherit"`
}

// StacksInherit controls inheritance behavior for stack processing.
type StacksInherit struct {
	// Metadata controls whether metadata fields are inherited from base components.
	// When true (default), all metadata fields except 'inherits' are inherited.
	// When false, metadata is per-component only (legacy behavior).
	Metadata *bool `yaml:"metadata,omitempty" json:"metadata,omitempty" mapstructure:"metadata"`
	// Source controls whether source configuration is inherited from base components.
	// When true (default), source configuration is inherited and deep merged.
	// When false, source is per-component only.
	Source *bool `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
}

// IsMetadataInheritanceEnabled returns whether metadata inheritance is enabled.
// Defaults to true if not explicitly set.
func (s *StacksInherit) IsMetadataInheritanceEnabled() bool {
	if s.Metadata == nil {
		return true // Default to true.
	}
	return *s.Metadata
}

// IsSourceInheritanceEnabled returns whether source inheritance is enabled.
// Defaults to true if not explicitly set.
func (s *StacksInherit) IsSourceInheritanceEnabled() bool {
	if s.Source == nil {
		return true // Default to true.
	}
	return *s.Source
}

type Workflows struct {
	BasePath string     `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	List     ListConfig `yaml:"list" json:"list" mapstructure:"list"`
}

type Logs struct {
	Color *bool  `yaml:"color,omitempty" json:"color,omitempty" mapstructure:"color"`
	File  string `yaml:"file" json:"file" mapstructure:"file"`
	Level string `yaml:"level" json:"level" mapstructure:"level"`
}

// Diagnostics contains machine-readable diagnostic event stream settings.
type Diagnostics struct {
	Enabled       bool   `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	File          string `yaml:"file" json:"file" mapstructure:"file"`
	IncludeOutput bool   `yaml:"include_output" json:"include_output" mapstructure:"include_output"`
}

// ErrorsConfig contains configuration for error handling.
type ErrorsConfig struct {
	Format ErrorFormatConfig `yaml:"format,omitempty" json:"format,omitempty" mapstructure:"format"`
	Sentry SentryConfig      `yaml:"sentry,omitempty" json:"sentry,omitempty" mapstructure:"sentry"`
}

// ErrorFormatConfig contains formatting options for errors.
type ErrorFormatConfig struct {
	Verbose bool `yaml:"verbose,omitempty" json:"verbose,omitempty" mapstructure:"verbose"`
}

// SentryConfig contains Sentry error reporting configuration.
type SentryConfig struct {
	Enabled             bool              `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	DSN                 string            `yaml:"dsn" json:"dsn" mapstructure:"dsn"`
	Environment         string            `yaml:"environment,omitempty" json:"environment,omitempty" mapstructure:"environment"`
	Release             string            `yaml:"release,omitempty" json:"release,omitempty" mapstructure:"release"`
	SampleRate          float64           `yaml:"sample_rate,omitempty" json:"sample_rate,omitempty" mapstructure:"sample_rate"`
	Debug               bool              `yaml:"debug,omitempty" json:"debug,omitempty" mapstructure:"debug"`
	Tags                map[string]string `yaml:"tags,omitempty" json:"tags,omitempty" mapstructure:"tags"`
	CaptureStackContext bool              `yaml:"capture_stack_context,omitempty" json:"capture_stack_context,omitempty" mapstructure:"capture_stack_context"`
}

type Context struct {
	Namespace          string `yaml:"namespace" json:"namespace" mapstructure:"namespace"`
	Tenant             string `yaml:"tenant" json:"tenant" mapstructure:"tenant"`
	Environment        string `yaml:"environment" json:"environment" mapstructure:"environment"`
	Stage              string `yaml:"stage" json:"stage" mapstructure:"stage"`
	Region             string `yaml:"region" json:"region" mapstructure:"region"`
	Component          string `yaml:"component" json:"component" mapstructure:"component"`
	BaseComponent      string `yaml:"base_component" json:"base_component" mapstructure:"base_component"`
	ComponentPath      string `yaml:"component_path" json:"component_path" mapstructure:"component_path"`
	Workspace          string `yaml:"workspace" json:"workspace" mapstructure:"workspace"`
	Attributes         []any  `yaml:"attributes" json:"attributes" mapstructure:"attributes"`
	File               string `yaml:"file" json:"file" mapstructure:"file"`
	Folder             string `yaml:"folder" json:"folder" mapstructure:"folder"`
	TerraformWorkspace string `yaml:"terraform_workspace" json:"terraform_workspace" mapstructure:"terraform_workspace"`
	Stack              string `yaml:"stack" json:"stack" mapstructure:"stack"`
}

type TerraformDocsReadmeSettings struct {
	Source        string `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	Enabled       bool   `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Format        string `yaml:"format,omitempty" json:"format,omitempty" mapstructure:"format"`
	ShowProviders *bool  `yaml:"show_providers,omitempty" json:"show_providers,omitempty" mapstructure:"show_providers"`
	ShowInputs    *bool  `yaml:"show_inputs,omitempty" json:"show_inputs,omitempty" mapstructure:"show_inputs"`
	ShowOutputs   *bool  `yaml:"show_outputs,omitempty" json:"show_outputs,omitempty" mapstructure:"show_outputs"`
	SortBy        string `yaml:"sort_by,omitempty" json:"sort_by,omitempty" mapstructure:"sort_by"`
	HideEmpty     bool   `yaml:"hide_empty,omitempty" json:"hide_empty,omitempty" mapstructure:"hide_empty"`
	IndentLevel   int    `yaml:"indent_level,omitempty" json:"indent_level,omitempty" mapstructure:"indent_level"`
}

type DocsGenerate struct {
	BaseDir   string                      `yaml:"base-dir,omitempty" json:"base-dir,omitempty" mapstructure:"base-dir"`
	Input     []any                       `yaml:"input,omitempty" json:"input,omitempty" mapstructure:"input"`
	Template  string                      `yaml:"template,omitempty" json:"template,omitempty" mapstructure:"template"`
	Output    string                      `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`
	Terraform TerraformDocsReadmeSettings `yaml:"terraform,omitempty" json:"terraform,omitempty" mapstructure:"terraform"`
	// Hooks declares lifecycle hooks (before.docs.generate / after.docs.generate) for this doc type.
	// The map is decoded into hook definitions by pkg/hooks, which schema cannot import.
	Hooks map[string]any `yaml:"hooks,omitempty" json:"hooks,omitempty" mapstructure:"hooks"`
}

type ArgsAndFlagsInfo struct {
	ComponentCommand       string
	AdditionalArgsAndFlags []string
	SubCommand             string
	SubCommand2            string
	ComponentFromArg       string
	GlobalOptions          []string
	TerraformCommand       string
	TerraformDir           string
	HelmfileCommand        string
	HelmfileDir            string
	PackerCommand          string
	PackerDir              string
	AnsibleCommand         string
	AnsibleDir             string
	ConfigDir              string
	StacksDir              string
	WorkflowsDir           string
	BasePath               string
	VendorBasePath         string
	DeployRunInit          string
	InitRunReconfigure     string
	InitPassVars           string
	// InitMode overrides components.terraform.init.mode from atmos.yaml (auto, always, never).
	InitMode string
	// InitReconfigure overrides components.terraform.init.reconfigure from atmos.yaml
	// (auto, always, never); supersedes the deprecated InitRunReconfigure.
	InitReconfigure string
	// InitUpgrade overrides components.terraform.init.upgrade from atmos.yaml (auto, always, never).
	InitUpgrade               string
	PlanSkipPlanfile          string
	AutoGenerateBackendFile   string
	AppendUserAgent           string
	UseTerraformPlan          bool
	PlanFile                  string
	DryRun                    bool
	SkipInit                  bool
	UploadStatus              bool
	NeedHelp                  bool
	JsonSchemaDir             string
	OpaDir                    string
	CueDir                    string
	AtmosManifestJsonSchema   string
	RedirectStdErr            string
	LogsLevel                 string
	LogsFile                  string
	LogsColor                 string
	SettingsListMergeStrategy string
	Query                     string
	Affected                  bool
	All                       bool
	Identity                  string
	ClusterName               string // EKS cluster name from --cluster-name flag.
	NeedsPathResolution       bool   // True if ComponentFromArg is a path that needs resolution.
}

// AuthContext holds active authentication credentials for multiple providers.
// This is the SINGLE SOURCE OF TRUTH for auth credentials, populated by the
// auth system during PostAuthenticate().
//
// AuthContext is used by:
// 1. In-process SDK calls (e.g., !terraform.state reading from S3)
// 2. Deriving ComponentEnvSection/ComponentEnvList for spawned processes
//
// It enables multiple cloud provider identities to be active simultaneously
// (e.g., AWS + GitHub credentials in the same component).
type AuthContext struct {
	// AWS holds AWS credentials if an AWS identity is active.
	AWS *AWSAuthContext `json:"aws,omitempty" yaml:"aws,omitempty"`

	// Azure holds Azure credentials if an Azure identity is active.
	Azure *AzureAuthContext `json:"azure,omitempty" yaml:"azure,omitempty"`

	// GCP holds GCP credentials if a GCP identity is active.
	GCP *GCPAuthContext `json:"gcp,omitempty" yaml:"gcp,omitempty" mapstructure:"gcp"`

	// Environment holds native environment/v1 credentials for in-process consumers.
	// Values remain invocation-scoped and are never exposed by whoami.
	Environment map[string]string `json:"environment,omitempty" yaml:"environment,omitempty" mapstructure:"environment"`

	// Future: Add other cloud providers as needed
	// GitHub *GitHubAuthContext `json:"github,omitempty" yaml:"github,omitempty"`
}

// AWSAuthContext holds AWS-specific authentication context.
// This is populated by the AWS auth system and consumed by AWS SDK calls.
type AWSAuthContext struct {
	// CredentialsFile is the absolute path to the AWS credentials file managed by Atmos.
	// Example: /home/user/.atmos/auth/aws-sso/credentials
	CredentialsFile string `json:"credentials_file" yaml:"credentials_file"`

	// ConfigFile is the absolute path to the AWS config file managed by Atmos.
	// Example: /home/user/.atmos/auth/aws-sso/config
	ConfigFile string `json:"config_file" yaml:"config_file"`

	// Profile is the AWS profile name to use from the credentials file.
	// This corresponds to the identity name in Atmos auth config.
	Profile string `json:"profile" yaml:"profile"`

	// Region is the AWS region (optional, may be empty if not specified in identity).
	Region string `json:"region,omitempty" yaml:"region,omitempty"`

	// EndpointURL is the optional AWS service endpoint resolver URL.
	EndpointURL string `json:"endpoint_url,omitempty" yaml:"endpoint_url,omitempty"`
}

// AzureAuthContext holds Azure-specific authentication context.
// This is populated by the Azure auth system and consumed by Azure SDK calls.
type AzureAuthContext struct {
	// CredentialsFile is the absolute path to the Azure credentials file managed by Atmos.
	// Example: /home/user/.azure/atmos/azure-oidc/credentials.json
	CredentialsFile string `json:"credentials_file" yaml:"credentials_file"`

	// Profile is the Azure profile name to use from the credentials file.
	// This corresponds to the identity name in Atmos auth config.
	Profile string `json:"profile" yaml:"profile"`

	// SubscriptionID is the Azure subscription ID.
	SubscriptionID string `json:"subscription_id" yaml:"subscription_id"`

	// TenantID is the Azure Active Directory tenant ID.
	TenantID string `json:"tenant_id" yaml:"tenant_id"`

	// Location is the Azure region/location (optional, e.g., "eastus").
	Location string `json:"location,omitempty" yaml:"location,omitempty"`

	// UseOIDC indicates whether to use OIDC authentication instead of CLI auth.
	// When true, Terraform will use ARM_USE_OIDC=true instead of ARM_USE_CLI=true.
	UseOIDC bool `json:"use_oidc,omitempty" yaml:"use_oidc,omitempty"`

	// ClientID is the Azure AD application (client) ID for OIDC authentication.
	// Required when UseOIDC is true.
	ClientID string `json:"client_id,omitempty" yaml:"client_id,omitempty"`

	// TokenFilePath is the path to the OIDC token file (e.g., from GitHub Actions).
	// Optional - if not set, AZURE_FEDERATED_TOKEN_FILE env var will be used.
	TokenFilePath string `json:"token_file_path,omitempty" yaml:"token_file_path,omitempty"`

	// CloudEnvironment is the Azure cloud environment name ("public", "usgovernment", "china").
	// Used to set ARM_ENVIRONMENT for Terraform and other Azure tooling in sovereign clouds.
	CloudEnvironment string `json:"cloud_environment,omitempty" yaml:"cloud_environment,omitempty"`

	// StorageConnectionString is the Azure Storage connection string (carrying the blob
	// endpoint + account credentials) used by in-process Azure Blob clients — e.g.
	// `!terraform.state` reading from an azurerm backend against a local emulator (Azurite).
	// Populated from AZURE_STORAGE_CONNECTION_STRING. Empty for real Azure, where the blob
	// endpoint is derived from the storage account and DefaultAzureCredential is used.
	StorageConnectionString string `json:"storage_connection_string,omitempty" yaml:"storage_connection_string,omitempty"`
}

// GCPAuthContext holds GCP-specific authentication context.
// This is populated by the GCP auth system and consumed by GCP SDK calls.
type GCPAuthContext struct {
	// ProjectID is the GCP project ID.
	ProjectID string `json:"project_id,omitempty" yaml:"project_id,omitempty" mapstructure:"project_id"`
	// ProjectName is a human-readable project name (optional).
	ProjectName string `json:"project_name,omitempty" yaml:"project_name,omitempty" mapstructure:"project_name"`
	// ServiceAccountEmail is the service account being used (when impersonating).
	ServiceAccountEmail string `json:"service_account_email,omitempty" yaml:"service_account_email,omitempty" mapstructure:"service_account_email"`
	// AccessToken is the OAuth2 access token.
	// This runtime context intentionally carries a token for SDK authentication.
	AccessToken string `json:"access_token,omitempty" yaml:"access_token,omitempty" mapstructure:"access_token"`
	// TokenExpiry is when the token expires.
	TokenExpiry time.Time `json:"token_expiry,omitempty" yaml:"token_expiry,omitempty" mapstructure:"token_expiry"`
	// Region is the GCP region (optional).
	Region string `json:"region,omitempty" yaml:"region,omitempty" mapstructure:"region"`
	// Location is the GCP location (optional, e.g., multi-region or zone).
	Location string `json:"location,omitempty" yaml:"location,omitempty" mapstructure:"location"`
	// ConfigDir is the directory for GCP config isolation.
	ConfigDir string `json:"config_dir,omitempty" yaml:"config_dir,omitempty" mapstructure:"config_dir"`
	// CredentialsFile is the path to the credentials file managed by Atmos.
	CredentialsFile string `json:"credentials_file,omitempty" yaml:"credentials_file,omitempty" mapstructure:"credentials_file"`
	// StorageEmulatorHost is the GCS emulator endpoint (from STORAGE_EMULATOR_HOST) used by
	// in-process GCS clients — e.g. `!terraform.state` reading from a GCS backend against a
	// local emulator. GCP is per-service (each SDK reads its own *_EMULATOR_HOST), so this
	// carries only the storage endpoint. Empty for real GCP.
	StorageEmulatorHost string `json:"storage_emulator_host,omitempty" yaml:"storage_emulator_host,omitempty" mapstructure:"storage_emulator_host"`
	// WithoutAuthentication disables GCP authentication for in-process clients pointed at a
	// local emulator that does not validate credentials (from CLOUDSDK_AUTH_DISABLE_CREDENTIALS).
	WithoutAuthentication bool `json:"without_authentication,omitempty" yaml:"without_authentication,omitempty" mapstructure:"without_authentication"`
}

type ConfigAndStacksInfo struct {
	StackFromArg      string
	Stack             string
	StackFile         string
	StackManifestName string // Stack-level 'name' override from manifest (highest precedence).
	ComponentType     string
	ComponentFromArg  string
	// ComponentPrompted records whether ComponentFromArg was filled in via an
	// interactive prompt rather than supplied on the command line.
	ComponentPrompted bool
	// StackPrompted is the Stack equivalent of ComponentPrompted.
	StackPrompted                 bool
	Component                     string
	ComponentFolderPrefix         string
	ComponentFolderPrefixReplaced string
	BaseComponentPath             string
	BaseComponent                 string
	FinalComponent                string
	Command                       string
	// ComponentCommand is the per-invocation executable override from --command.
	ComponentCommand          string
	SubCommand                string
	SubCommand2               string
	StackSection              AtmosSectionMapType
	ComponentSection          AtmosSectionMapType
	ComponentVarsSection      AtmosSectionMapType
	ComponentSettingsSection  AtmosSectionMapType
	ComponentOverridesSection AtmosSectionMapType
	ComponentProvidersSection AtmosSectionMapType
	ComponentHooksSection     AtmosSectionMapType
	ComponentEnvSection       AtmosSectionMapType
	ComponentAuthSection      AtmosSectionMapType
	ComponentEnvList          []string
	// SourceAuthorization is an invocation-only header for a resolved registry archive.
	SourceAuthorization *SourceAuthorization `json:"-" yaml:"-" mapstructure:"-"`
	// IAMSession is the invocation-only AWS session of a role the component configuration assumed.
	// In-process source downloads use it so they run as the same principal as the component's commands.
	IAMSession map[string]string `json:"-" yaml:"-" mapstructure:"-"`
	// TerraformSecretVarKeys holds the set of top-level keys in ComponentVarsSection
	// whose value contains a resolved secret (detected via the masker). These variables
	// are excluded from the on-disk Terraform varfile and injected at runtime as
	// TF_VAR_<name> environment variables instead, so plaintext secrets never hit disk.
	// Computed once early in the execution pipeline (right after secret resolution,
	// before auth credentials are registered) to keep the varfile-write and env-assembly
	// steps consistent.
	TerraformSecretVarKeys map[string]bool
	// PreparedSensitiveInputKeys preserves plugin sensitivity even for empty input values.
	PreparedSensitiveInputKeys map[string]bool
	// TerraformSecretVarKeysComputed reports that TerraformSecretVarKeys was computed for the current
	// ComponentVarsSection. An empty TerraformSecretVarKeys alone cannot tell "no secret inputs" from
	// "not classified yet", and consumers that expose inputs must treat the latter as secret.
	TerraformSecretVarKeysComputed bool
	// ConfigurationSensitiveInputKeys retains provider-declared sensitivity independently of masking.
	ConfigurationSensitiveInputKeys map[string]bool
	// SanitizedEnv holds the sanitized process environment from auth.
	// When set, subprocess execution uses this instead of re-reading os.Environ(),
	// which would reintroduce problematic vars (e.g., IRSA credentials on EKS pods).
	SanitizedEnv            []string
	ComponentBackendSection AtmosSectionMapType
	// BackendFileGeneration is the prepared component's invocation-local choice.
	// Nil retains the project-wide auto_generate_backend_file default.
	BackendFileGeneration *bool `json:"-" yaml:"-" mapstructure:"-"`
	// ComponentRetrySection holds the per-component `retry:` block parsed from stack
	// manifests. When non-nil and `Conditions` is populated, each subprocess invocation
	// in the terraform execution pipeline (init, workspace, main) is retried independently
	// on errors whose captured output matches a `Conditions` regex.
	ComponentRetrySection *RetryConfig
	// AuthContext holds active authentication credentials for cloud providers.
	// This is the SINGLE SOURCE OF TRUTH for auth credentials.
	// ComponentEnvSection/ComponentEnvList are derived from this context.
	AuthContext *AuthContext
	// AuthManager holds the authentication manager instance used to create AuthContext.
	// This is needed for nested operations (e.g., nested !terraform.state functions)
	// that require re-authentication or access to the original authentication chain.
	//
	// Type is 'any' to avoid circular dependency:
	//   - Using auth.AuthManager would require importing pkg/auth
	//   - pkg/auth already imports pkg/schema (for ConfigAndStacksInfo)
	//   - This would create: schema → auth → schema (circular dependency error)
	//   - Type assertions are used at usage sites to recover type safety
	AuthManager  any
	AuthDisabled bool
	// EvaluationPaths limits list value evaluation; nil evaluates every field.
	EvaluationPaths [][]string
	// DeferredMergeContexts holds the per-section deferred-merge contexts recovered from the
	// FindStacksMap cache for this component, keyed by section name (vars, settings, env, auth,
	// providers, required_providers, hooks, test, generate). A later, per-invocation stage
	// resolves the deferred YAML functions they hold (!template, !terraform.output, !labels,
	// etc.) with a real processor and deep-merges the result against any concrete override at
	// the same path.
	//
	// Type is 'any' (concretely internal/exec.ComponentDeferredContexts) for the same reason as
	// AuthManager above: pkg/merge imports pkg/schema, so a concretely-typed field naming an
	// internal/exec or pkg/merge type here would risk an import cycle. Type-assert at usage sites.
	DeferredMergeContexts any
	// SecretsMaskOnly indicates an inspection command (describe/list) is resolving YAML
	// functions with masking enabled. When true, the `!secret` resolver returns the mask
	// replacement WITHOUT retrieving from the backend (no credentials required). Value-
	// producing commands (secret get/pull/push, terraform plan/apply/output) leave this false.
	SecretsMaskOnly      bool
	ComponentBackendType string
	// Flags holds the fully resolved terraform CLI execution flags for this
	// component (merged: atmos.yaml global default < stack-level
	// `terraform: flags:` < component's own `flags:` block). An explicit
	// CLI-typed compat flag in AdditionalArgsAndFlags still wins over this
	// at injection time.
	Flags TerraformFlags
	// RequiredVersion is the Terraform version constraint (e.g., ">= 1.10.1").
	// This is extracted from terraform.required_version or components.terraform.<name>.required_version.
	RequiredVersion string
	// RequiredProviders maps provider names to their configuration.
	// Example: {"aws": {"source": "hashicorp/aws", "version": "~> 5.0"}}.
	// This is extracted from terraform.required_providers or components.terraform.<name>.required_providers.
	RequiredProviders      map[string]map[string]any
	AdditionalArgsAndFlags []string
	GlobalOptions          []string
	BasePath               string
	VendorBasePathFlag     string
	TerraformCommand       string
	TerraformDir           string
	HelmfileCommand        string
	HelmfileDir            string
	PackerCommand          string
	PackerDir              string
	AnsibleCommand         string
	AnsibleDir             string
	ConfigDir              string
	StacksDir              string
	WorkflowsDir           string
	Context                Context
	ContextPrefix          string
	DeployRunInit          string
	InitRunReconfigure     string
	InitPassVars           string
	// InitMode overrides components.terraform.init.mode from atmos.yaml (auto, always, never).
	InitMode string
	// InitReconfigure overrides components.terraform.init.reconfigure from atmos.yaml
	// (auto, always, never); supersedes the deprecated InitRunReconfigure.
	InitReconfigure string
	// InitUpgrade overrides components.terraform.init.upgrade from atmos.yaml (auto, always, never).
	InitUpgrade             string
	PlanSkipPlanfile        string
	AutoGenerateBackendFile string
	UseTerraformPlan        bool
	PlanFile                string
	StoredPlanFile          string
	// ConfigurationPlanImplicit retains implicit selection after restoration fills PlanFile.
	ConfigurationPlanImplicit bool `yaml:"-" json:"-" mapstructure:"-"`
	// ConfigurationPlanWorkdirExact reports that the working directory of the restored saved plan
	// matched the reviewed digest byte for byte during this invocation, so its variable file is the
	// reviewed one. A directory accepted only as a verified rebuild never sets it: the rebuild digest
	// leaves the variable files out.
	ConfigurationPlanWorkdirExact bool `yaml:"-" json:"-" mapstructure:"-"`
	// ConfigurationPlanVarfile holds the bytes of that variable file as they were read around the
	// digest comparison. A hook binds these bytes, never a later read of the file, so what it consumes is
	// what the verification covered.
	ConfigurationPlanVarfile []byte `yaml:"-" json:"-" mapstructure:"-"`
	// VerifyPlanMode carries the explicit CLI planfile-verify override for `deploy`
	// (--verify-plan => fail, --verify-plan=false => off; empty when the flag is unset).
	// It is resolved against config + CI mode via planfile.ResolveVerifyMode at the
	// before.terraform.deploy hook (download decision) and the RunE verify gate.
	VerifyPlanMode            PlanfileVerifyMode
	DryRun                    bool
	SkipInit                  bool
	UploadStatus              bool
	ComponentInheritanceChain []string
	ComponentImportsSection   []string
	NeedHelp                  bool
	ComponentIsAbstract       bool
	ComponentIsEnabled        bool
	ComponentIsLocked         bool
	ComponentMetadataSection  AtmosSectionMapType
	TerraformWorkspace        string
	JsonSchemaDir             string
	OpaDir                    string
	CueDir                    string
	AtmosManifestJsonSchema   string
	AtmosCliConfigPath        string
	AtmosBasePath             string
	ProfilesFromArg           []string
	RedirectStdErr            string
	LogsLevel                 string
	LogsFile                  string
	LogsColor                 string
	SettingsListMergeStrategy string
	Query                     string
	AtmosConfigFilesFromArg   []string
	AtmosConfigDirsFromArg    []string
	ProcessTemplates          bool
	ProcessFunctions          bool
	// UseMocks resolves Terraform state/output YAML functions from the referenced
	// component's literal `mocks` map instead of remote Terraform state.
	UseMocks bool
	// MocksMode overrides components.terraform.mocks.mode from atmos.yaml (fallback, always)
	// for this run; set by `--use-mocks=fallback|always`.
	MocksMode  string
	Skip       []string
	CliArgs    []string
	Affected   bool
	All        bool
	Components []string
	Tags       []string
	Labels     map[string]string
	// IncludeDependencies expands a multi-component selection with everything
	// the selected components depend on: 0 = off, -1 = unlimited depth,
	// N>0 = N dependency levels.
	IncludeDependencies int
	// IncludeDependents expands a multi-component selection with everything
	// that depends on the selected components: 0 = off, -1 = unlimited depth,
	// N>0 = N dependent levels.
	IncludeDependents          int
	MaxConcurrency             int
	TerraformFailureMode       string
	FailFast                   bool
	KeepGoing                  bool
	DisablePluginCache         bool
	TerraformLogOrder          string
	TerraformPlanHide          []string
	TerraformPlanHideNoChanges bool
	TerraformPlanSummaryFile   string
	Identity                   string
	// RequestedIdentity preserves the CLI/environment choice before authentication
	// stores an auto-selected identity. Nil means Identity has not been rewritten.
	RequestedIdentity *string
	// ComponentProviderOptions are the configuration provider options set on the command line or in
	// the environment, by provider section. Unset options are absent.
	ComponentProviderOptions map[string]map[string]ComponentProviderOption
	ClusterName              string // EKS cluster name from --cluster-name flag.
	NeedsPathResolution      bool   // True if ComponentFromArg is a path that needs resolution.
	UIEnabled                bool   // Enable streaming UI mode for terraform commands.
	UIFlagExplicitlySet      bool   // Whether --ui flag was explicitly set (vs. config/default).

	// NodeHooks fires lifecycle hooks around each component in bulk Terraform
	// and single-component Helmfile runs. Single-component Terraform commands
	// that need a prepared workdir also use its optional BeforePrepared callback;
	// their after-hooks remain owned by the command's success/error handlers.
	NodeHooks ComponentNodeHooks

	// TerraformPlanCIResultHandler is called once after a graph-backed
	// multi-component Terraform plan/apply/destroy run completes. It
	// centralizes CI output writes for concurrent execution so GitHub
	// summary/output files are not written by worker goroutines.
	TerraformPlanCIResultHandler TerraformPlanCIResultHandler

	// TerraformPlanCIBeforeHandler is called once, right before the scheduler
	// starts a graph-backed multi-component Terraform plan/apply/destroy run,
	// with the resolved and filtered node list — the before-side counterpart
	// to TerraformPlanCIResultHandler, letting CI create real per-component
	// pending statuses up front instead of one component-less status.
	TerraformPlanCIBeforeHandler TerraformPlanCIBeforeHandler

	// RCCleanup, when non-nil, removes the temporary Terraform CLI config file
	// (TF_CLI_CONFIG_FILE) generated for this run. It is registered during env
	// assembly and invoked (deferred) after the whole terraform pipeline completes,
	// so the temp file survives init, workspace, and plan/apply subprocesses.
	// Transient runtime state — not serialized.
	RCCleanup func() error `yaml:"-" json:"-" mapstructure:"-"`

	// TerraformCache holds the started registry cache (*pkg/terraform/cache.Setup),
	// typed as any to avoid a schema→cache import cycle. When non-nil, env assembly
	// merges its CLI-config contribution (network_mirror + module host overrides)
	// into the generated RC. Transient runtime state — not serialized.
	TerraformCache any `yaml:"-" json:"-" mapstructure:"-"`

	// TerraformCacheExternal indicates the caller owns the registry cache lifecycle
	// (started it and will close it). When true, ExecuteTerraform reuses the
	// pre-set TerraformCache and does not start, verify, or close its own. Used by
	// `atmos terraform cache mirror` to share one proxy across components.
	TerraformCacheExternal bool `yaml:"-" json:"-" mapstructure:"-"`

	// ExecMetadataDetailedExitCodeAdded is set by buildPlanSubcommandArgs when
	// -detailed-exitcode was added to a `plan` invocation specifically because
	// exec-metadata capture required it (FR-006e), not because the user
	// explicitly passed --upload-status. executeMainTerraformCommand consults
	// this to decide whether to locally neutralize a resulting exit code 2
	// ("changes detected") for Atmos's own returned status, without touching
	// atmosConfig.CI.Enabled or mapCIExitCode's own gate (research.md Decision
	// 36). Transient runtime state — not serialized.
	ExecMetadataDetailedExitCodeAdded bool `yaml:"-" json:"-" mapstructure:"-"`

	// ExecMetadataRawExitCode is the terraform/tofu subprocess's own exit code
	// for the main plan/apply/deploy invocation, captured by
	// executeMainTerraformCommand before CI-mode's mapCIExitCode remapping (and
	// before this feature's own local exit-2 neutralization) is applied.
	// Threaded up to captureExecMetadataSync so TerraformExecData.exit_code
	// (FR-006e) reports the real, unmasked subprocess outcome even when
	// Atmos's own returned error is remapped/neutralized. Transient runtime
	// state — not serialized.
	ExecMetadataRawExitCode int `yaml:"-" json:"-" mapstructure:"-"`

	// ExecMetadataRawOutput is the main plan/apply/deploy subprocess's own
	// combined stdout+stderr, captured by executeCommandPipeline scoped to
	// only that invocation — not the combined init+workspace-select+main
	// buffer other consumers (e.g. CI job-summary hooks) use. Threaded up to
	// captureExecMetadataSync so the exec-metadata parser sees only the real
	// plan/apply's own output (FR-006f, research.md Decision 32). Transient
	// runtime state — not serialized.
	ExecMetadataRawOutput string `yaml:"-" json:"-" mapstructure:"-"`

	// ComponentExecution holds hooks and extra arguments that a configuration provider
	// evaluated for this component. The Terraform pipeline applies them per phase
	// (implicit init and the requested command match independently). Transient
	// runtime state — not serialized.
	ComponentExecution *ComponentExecution `yaml:"-" json:"-" mapstructure:"-"`

	// ExecMetadataRawMetrics holds a *process.ProcessMetrics (pkg/metrics/process)
	// combining the main plan/apply/deploy subprocess tree's resource usage with
	// atmos's own self-usage, captured by executeMainTerraformCommand. Typed as
	// `any` rather than *process.ProcessMetrics to avoid an import cycle
	// (pkg/metrics/process imports pkg/schema for the settings gate on its own
	// display helpers); callers type-assert back to *process.ProcessMetrics.
	// Threaded up to captureExecMetadataSync so TerraformExecData.metrics
	// reflects the subprocess tree, not just atmos's own usage. Transient
	// runtime state — not serialized.
	ExecMetadataRawMetrics any `yaml:"-" json:"-" mapstructure:"-"`

	// InitSkipped records that the implicit terraform init was skipped this
	// invocation because the init fingerprint was up to date.
	InitSkipped bool `yaml:"-" json:"-" mapstructure:"-"`

	// StackLocalsSection holds the stack manifest's file-level locals that apply to this
	// component's type. Component locals live in ComponentSection; the Starlark context
	// layers them over these. Transient runtime state — not serialized.
	StackLocalsSection map[string]any `yaml:"-" json:"-" mapstructure:"-"`
}

// GetComponentEnvSection returns the component's env section map.
// This implements the utils.EnvVarContext interface.
func (c *ConfigAndStacksInfo) GetComponentEnvSection() map[string]any {
	if c == nil {
		return nil
	}
	return c.ComponentEnvSection
}

type BackoffStrategy string

// Backoff strategies constants.
var (
	BackoffConstant    BackoffStrategy = "constant"
	BackoffLinear      BackoffStrategy = "linear"
	BackoffExponential BackoffStrategy = "exponential"
)

// RetryConfig represents the retry configuration.
// Pointer types are used to distinguish between "not specified" (nil) and "explicitly set to zero".
// - nil means the feature is disabled or unlimited (e.g., nil MaxAttempts = unlimited retries).
// - Explicitly setting a value to zero is invalid and will cause a validation error.
type RetryConfig struct {
	MaxAttempts     *int            `yaml:"max_attempts,omitempty" json:"max_attempts,omitempty" mapstructure:"max_attempts"`
	BackoffStrategy BackoffStrategy `yaml:"backoff_strategy,omitempty" json:"backoff_strategy,omitempty" mapstructure:"backoff_strategy"`
	InitialDelay    *time.Duration  `yaml:"initial_delay,omitempty" json:"initial_delay,omitempty" mapstructure:"initial_delay"`
	MaxDelay        *time.Duration  `yaml:"max_delay,omitempty" json:"max_delay,omitempty" mapstructure:"max_delay"`
	RandomJitter    *float64        `yaml:"random_jitter,omitempty" json:"random_jitter,omitempty" mapstructure:"random_jitter"`
	Multiplier      *float64        `yaml:"multiplier,omitempty" json:"multiplier,omitempty" mapstructure:"multiplier"`
	MaxElapsedTime  *time.Duration  `yaml:"max_elapsed_time,omitempty" json:"max_elapsed_time,omitempty" mapstructure:"max_elapsed_time"`
	// Conditions is a list of regex patterns matched against captured subprocess output
	// to decide whether an error is recoverable and the command should be retried.
	// When empty or nil, no pattern-based retry is performed (all failures are terminal).
	// Patterns may be wrapped in optional /.../ delimiters for readability.
	Conditions []string `yaml:"conditions,omitempty" json:"conditions,omitempty" mapstructure:"conditions"`
}

// EKS update-kubeconfig

type AwsEksUpdateKubeconfigContext struct {
	Component   string
	Stack       string
	Profile     string
	ClusterName string
	Kubeconfig  string
	RoleArn     string
	DryRun      bool
	Verbose     bool
	Alias       string
	Namespace   string
	Tenant      string
	Environment string
	Stage       string
	Region      string
}

// Integrations

type Integrations struct {
	Atlantis Atlantis            `yaml:"atlantis,omitempty" json:"atlantis,omitempty" mapstructure:"atlantis"`
	GitHub   AtmosSectionMapType `yaml:"github,omitempty" json:"github,omitempty" mapstructure:"github"`
	Pro      AtmosSectionMapType `yaml:"pro,omitempty" json:"pro,omitempty" mapstructure:"pro"`
}

// Validation schemas

type ResourcePath struct {
	BasePath string `yaml:"base_path,omitempty" json:"base_path,omitempty" mapstructure:"base_path"`
}

type SchemaRegistry struct {
	Manifest string   `yaml:"manifest,omitempty" json:"manifest,omitempty" mapstructure:"manifest"`
	Schema   string   `yaml:"schema,omitempty" json:"schema,omitempty" mapstructure:"schema"`
	Matches  []string `yaml:"matches,omitempty" json:"matches,omitempty" mapstructure:"matches"`
}

type ValidationItem struct {
	SchemaType  string   `yaml:"schema_type" json:"schema_type" mapstructure:"schema_type"`
	SchemaPath  string   `yaml:"schema_path" json:"schema_path" mapstructure:"schema_path"`
	ModulePaths []string `yaml:"module_paths" json:"module_paths" mapstructure:"module_paths"`
	Description string   `yaml:"description" json:"description" mapstructure:"description"`
	Disabled    bool     `yaml:"disabled" json:"disabled" mapstructure:"disabled"`
	Timeout     int      `yaml:"timeout" json:"timeout" mapstructure:"timeout"`
}

type Validation map[string]ValidationItem

// Affected Atmos components and stacks given two Git commits

type Affected struct {
	Component            string              `yaml:"component" json:"component" mapstructure:"component"`
	ComponentType        string              `yaml:"component_type" json:"component_type" mapstructure:"component_type"`
	ComponentPath        string              `yaml:"component_path" json:"component_path" mapstructure:"component_path"`
	Namespace            string              `yaml:"namespace,omitempty" json:"namespace,omitempty" mapstructure:"namespace"`
	Tenant               string              `yaml:"tenant,omitempty" json:"tenant,omitempty" mapstructure:"tenant"`
	Environment          string              `yaml:"environment,omitempty" json:"environment,omitempty" mapstructure:"environment"`
	Stage                string              `yaml:"stage,omitempty" json:"stage,omitempty" mapstructure:"stage"`
	Stack                string              `yaml:"stack" json:"stack" mapstructure:"stack"`
	StackSlug            string              `yaml:"stack_slug" json:"stack_slug" mapstructure:"stack_slug"`
	SpaceliftStack       string              `yaml:"spacelift_stack,omitempty" json:"spacelift_stack,omitempty" mapstructure:"spacelift_stack"`
	AtlantisProject      string              `yaml:"atlantis_project,omitempty" json:"atlantis_project,omitempty" mapstructure:"atlantis_project"`
	Affected             string              `yaml:"affected" json:"affected" mapstructure:"affected"`
	AffectedAll          []string            `yaml:"affected_all" json:"affected_all" mapstructure:"affected_all"`
	File                 string              `yaml:"file,omitempty" json:"file,omitempty" mapstructure:"file"`
	Folder               string              `yaml:"folder,omitempty" json:"folder,omitempty" mapstructure:"folder"`
	Dependents           []Dependent         `yaml:"dependents" json:"dependents" mapstructure:"dependents"`
	IncludedInDependents bool                `yaml:"included_in_dependents" json:"included_in_dependents" mapstructure:"included_in_dependents"`
	Settings             AtmosSectionMapType `yaml:"settings" json:"settings" mapstructure:"settings"`
	Deleted              bool                `yaml:"deleted,omitempty" json:"deleted,omitempty" mapstructure:"deleted"`
	DeletionType         string              `yaml:"deletion_type,omitempty" json:"deletion_type,omitempty" mapstructure:"deletion_type"`
}

type BaseComponentConfig struct {
	BaseComponentVars              AtmosSectionMapType
	BaseComponentSettings          AtmosSectionMapType
	BaseComponentEnv               AtmosSectionMapType
	BaseComponentAuth              AtmosSectionMapType
	BaseComponentSecrets           AtmosSectionMapType
	BaseComponentDependencies      AtmosSectionMapType
	BaseComponentLocals            AtmosSectionMapType // Component-level locals for template processing.
	BaseComponentMetadata          AtmosSectionMapType
	BaseComponentProviders         AtmosSectionMapType
	BaseComponentRequiredProviders AtmosSectionMapType
	BaseComponentRequiredVersion   string
	BaseComponentHooks             AtmosSectionMapType
	BaseComponentTest              AtmosSectionMapType
	BaseComponentMocks             AtmosSectionMapType
	// BaseComponentGenerate holds the generate section configuration from the base component,
	// defining auxiliary files to be generated for this component.
	BaseComponentGenerate                  AtmosSectionMapType
	BaseComponentProvider                  string
	BaseComponentPaths                     any
	BaseComponentManifests                 any
	BaseComponentValidate                  any
	BaseComponentPlugins                   any
	BaseComponentRender                    AtmosSectionMapType
	BaseComponentHelm                      AtmosSectionMapType
	BaseComponentCloudFormation            AtmosSectionMapType
	FinalBaseComponentName                 string
	BaseComponentCommand                   string
	BaseComponentBackendType               string
	BaseComponentBackendSection            AtmosSectionMapType
	BaseComponentRemoteStateBackendType    string
	BaseComponentRemoteStateBackendSection AtmosSectionMapType
	BaseComponentSourceSection             AtmosSectionMapType
	BaseComponentProvisionSection          AtmosSectionMapType
	// BaseComponentFlags holds the terraform CLI execution flag defaults inherited
	// from base components (metadata.inherits / top-level `component`).
	BaseComponentFlags AtmosSectionMapType
	// BaseComponentRetry holds the raw retry configuration inherited from base components.
	// It is deep-merged with the child component's retry block by mergeComponentConfigurations.
	BaseComponentRetry        AtmosSectionMapType
	ComponentInheritanceChain []string
	// BaseComponentUnsetSections names the sections a base component sets to `!unset`.
	// The stack-level (global) layer of these sections is dropped in the final merge.
	BaseComponentUnsetSections []string
}

// Stack imports (`import` section)

const (
	StackImportNestedImportsLocal  = "local"
	StackImportNestedImportsRemote = "remote"
)

// ImportsSettings holds global defaults applied when processing stack imports.
type ImportsSettings struct {
	// TTL is the default cache duration for the cloned source repos of remote (git)
	// imports, applied when a per-import `ttl` is not set. See StackImport.TTL for the
	// caching semantics and accepted formats.
	TTL string `yaml:"ttl,omitempty" json:"ttl,omitempty" mapstructure:"ttl"`
	// Identity is the default Atmos Auth identity for remote imports that do not name their own.
	// See StackImport.Identity.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

type StackImport struct {
	Deployment string         `yaml:"deployment,omitempty" json:"deployment,omitempty" mapstructure:"deployment"`
	Inputs     map[string]any `yaml:"inputs,omitempty" json:"inputs,omitempty" mapstructure:"inputs"`
	// SourceIndex is the original zero-based position in the manifest's import list.
	// It preserves source locations when conditional imports are filtered out.
	SourceIndex                 int                 `yaml:"-" json:"-" mapstructure:"-"`
	Path                        string              `yaml:"path" json:"path" mapstructure:"path"`
	Context                     AtmosSectionMapType `yaml:"context" json:"context" mapstructure:"context"`
	SkipTemplatesProcessing     bool                `yaml:"skip_templates_processing,omitempty" json:"skip_templates_processing,omitempty" mapstructure:"skip_templates_processing"`
	IgnoreMissingTemplateValues bool                `yaml:"ignore_missing_template_values,omitempty" json:"ignore_missing_template_values,omitempty" mapstructure:"ignore_missing_template_values"`
	SkipIfMissing               bool                `yaml:"skip_if_missing,omitempty" json:"skip_if_missing,omitempty" mapstructure:"skip_if_missing"`
	NestedImports               string              `yaml:"nested_imports,omitempty" json:"nested_imports,omitempty" mapstructure:"nested_imports"`
	// When is an optional condition (`ci`, `local`, `always`, `never`, or a CEL expression) gating
	// whether this import is processed at all. An unset condition always imports. It is evaluated
	// while the stack manifest is read, against runtime facts: CI detection and the process
	// environment (the CEL `env` map), plus literal native labels and tags from the current import
	// scope (the CEL `labels` map and `tags` list). Stack metadata is unavailable to `atmos.yaml` imports.
	When Condition `yaml:"when,omitempty" json:"when,omitempty" mapstructure:"when"`
	// TTL is the cache duration for the cloned source repo of a remote (git) import.
	// When set, the cloned source is reused across Atmos invocations until it expires,
	// so a warm cache (e.g. GitHub Actions cache of the imports cache dir) skips the
	// re-clone. Within a single invocation a source repo is always cloned at most once,
	// regardless of TTL. When unset, the source is re-cloned once per invocation.
	// Examples: "0s" (always re-fetch), "5m", "1h", "7d", or keywords like "daily".
	TTL string `yaml:"ttl,omitempty" json:"ttl,omitempty" mapstructure:"ttl"`
	// Identity names the Atmos Auth identity used to fetch this remote import. It overrides
	// `imports.identity`. Ignored for local imports. Command-level `--identity` does not
	// override the identity of a remote import.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

// Dependencies

type DependsOn map[any]Context

type Dependent struct {
	Component            string              `yaml:"component" json:"component" mapstructure:"component"`
	ComponentType        string              `yaml:"component_type" json:"component_type" mapstructure:"component_type"`
	ComponentPath        string              `yaml:"component_path" json:"component_path" mapstructure:"component_path"`
	Namespace            string              `yaml:"namespace,omitempty" json:"namespace,omitempty" mapstructure:"namespace"`
	Tenant               string              `yaml:"tenant,omitempty" json:"tenant,omitempty" mapstructure:"tenant"`
	Environment          string              `yaml:"environment,omitempty" json:"environment,omitempty" mapstructure:"environment"`
	Stage                string              `yaml:"stage,omitempty" json:"stage,omitempty" mapstructure:"stage"`
	Stack                string              `yaml:"stack" json:"stack" mapstructure:"stack"`
	StackSlug            string              `yaml:"stack_slug" json:"stack_slug" mapstructure:"stack_slug"`
	SpaceliftStack       string              `yaml:"spacelift_stack,omitempty" json:"spacelift_stack,omitempty" mapstructure:"spacelift_stack"`
	AtlantisProject      string              `yaml:"atlantis_project,omitempty" json:"atlantis_project,omitempty" mapstructure:"atlantis_project"`
	Dependents           []Dependent         `yaml:"dependents" json:"dependents" mapstructure:"dependents"`
	IncludedInDependents bool                `yaml:"included_in_dependents" json:"included_in_dependents" mapstructure:"included_in_dependents"`
	Settings             AtmosSectionMapType `yaml:"settings" json:"settings" mapstructure:"settings"`
	// Metadata is the dependent component's `metadata` section. It is only populated by
	// `describe affected --include-dependents` so the `--tags` / `--labels` selectors can be applied to
	// dependents, and is never serialized.
	Metadata AtmosSectionMapType `yaml:"-" json:"-" mapstructure:"-"`
}

// Settings

type SettingsSpacelift AtmosSectionMapType

type Settings struct {
	DependsOn DependsOn         `yaml:"depends_on,omitempty" json:"depends_on,omitempty" mapstructure:"depends_on"`
	Spacelift SettingsSpacelift `yaml:"spacelift,omitempty" json:"spacelift,omitempty" mapstructure:"spacelift"`
	Templates Templates         `yaml:"templates,omitempty" json:"templates,omitempty" mapstructure:"templates"`
}

// ConfigSourcesStackDependency defines schema for sources of config sections.
type ConfigSourcesStackDependency struct {
	DependencyType   string `yaml:"dependency_type" json:"dependency_type" mapstructure:"dependency_type"`
	StackFile        string `yaml:"stack_file" json:"stack_file" mapstructure:"stack_file"`
	StackFileSection string `yaml:"stack_file_section" json:"stack_file_section" mapstructure:"stack_file_section"`
	VariableValue    any    `yaml:"variable_value" json:"variable_value" mapstructure:"variable_value"`
}

type ConfigSourcesStackDependencies []ConfigSourcesStackDependency

type ConfigSourcesItem struct {
	FinalValue        any                            `yaml:"final_value" json:"final_value" mapstructure:"final_value"`
	Name              string                         `yaml:"name" json:"name" mapstructure:"name"`
	StackDependencies ConfigSourcesStackDependencies `yaml:"stack_dependencies" json:"stack_dependencies" mapstructure:"stack_dependencies"`
}

type ConfigSources map[string]map[string]ConfigSourcesItem

// Atmos vendoring (`vendor.yaml` file)

type AtmosVendorSource struct {
	Component     string             `yaml:"component" json:"component" mapstructure:"component"`
	Source        string             `yaml:"source" json:"source" mapstructure:"source"`
	Version       string             `yaml:"version" json:"version" mapstructure:"version"`
	File          string             `yaml:"file" json:"file" mapstructure:"file"`
	Targets       AtmosVendorTargets `yaml:"targets" json:"targets" mapstructure:"targets"`
	IncludedPaths []string           `yaml:"included_paths,omitempty" json:"included_paths,omitempty" mapstructure:"included_paths"`
	ExcludedPaths []string           `yaml:"excluded_paths,omitempty" json:"excluded_paths,omitempty" mapstructure:"excluded_paths"`
	Tags          []string           `yaml:"tags" json:"tags" mapstructure:"tags"`
	Retry         *RetryConfig       `yaml:"retry,omitempty" json:"retry,omitempty" mapstructure:"retry"`
	Constraints   *VendorConstraints `yaml:"constraints,omitempty" json:"constraints,omitempty" mapstructure:"constraints"`
	// Identity names the Atmos Auth identity used to fetch this source. It overrides
	// `vendor.identity`. The `--identity` flag overrides both for `atmos vendor pull` only,
	// not for component commands.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
	// BasePath is the directory of the vendor manifest that declared this source. Atmos sets it
	// while reading manifests so that a relative local `source` stays anchored to the file that
	// declares it, even after sources from imported manifests are merged into one flat list.
	// Not part of the user-facing schema — it is never read from or written to YAML/JSON.
	BasePath string `yaml:"-" json:"-" mapstructure:"-"`
}

// VendorConstraints controls which upstream versions `atmos vendor update` may
// select for a vendored source.
type VendorConstraints struct {
	// Version is a semver constraint (Masterminds/semver syntax, e.g. "^1.0.0", "~1.2.3", ">=1 <2").
	Version string `yaml:"version,omitempty" json:"version,omitempty" mapstructure:"version"`
	// ExcludedVersions lists versions to skip; supports exact values and wildcard patterns (e.g. "1.5.*").
	ExcludedVersions []string `yaml:"excluded_versions,omitempty" json:"excluded_versions,omitempty" mapstructure:"excluded_versions"`
	// NoPrereleases, when true, excludes pre-release versions (alpha, beta, rc, …).
	NoPrereleases bool `yaml:"no_prereleases,omitempty" json:"no_prereleases,omitempty" mapstructure:"no_prereleases"`
}

type AtmosVendorSpec struct {
	Imports []string            `yaml:"imports,omitempty" json:"imports,omitempty" mapstructure:"imports"`
	Sources []AtmosVendorSource `yaml:"sources" json:"sources" mapstructure:"sources"`
}

type AtmosVendorMetadata struct {
	Name        string `yaml:"name" json:"name" mapstructure:"name"`
	Description string `yaml:"description" json:"description" mapstructure:"description"`
}

type AtmosVendorConfig struct {
	ApiVersion string `yaml:"apiVersion" json:"apiVersion" mapstructure:"apiVersion"`
	Kind       string `yaml:"kind" json:"kind" mapstructure:"kind"`
	Metadata   AtmosVendorMetadata
	Spec       AtmosVendorSpec `yaml:"spec" json:"spec" mapstructure:"spec"`
}

// ComponentManifest defines the structure of the component manifest file (component.yaml).
type ComponentManifest struct {
	APIVersion string         `yaml:"apiVersion,omitempty" json:"apiVersion,omitempty" mapstructure:"apiVersion"`
	Kind       string         `yaml:"kind,omitempty" json:"kind,omitempty" mapstructure:"kind"`
	Metadata   map[string]any `yaml:"metadata,omitempty" json:"metadata,omitempty" mapstructure:"metadata"`
	Spec       map[string]any `yaml:"spec,omitempty" json:"spec,omitempty" mapstructure:"spec"`
	Vars       map[string]any `yaml:"vars,omitempty" json:"vars,omitempty" mapstructure:"vars"`
}

type Vendor struct {
	// MaxConcurrency bounds concurrent preparation and update checks; earlier editions restore one worker.
	MaxConcurrency int `yaml:"max_concurrency,omitempty" json:"max_concurrency,omitempty" mapstructure:"max_concurrency" jsonschema:"minimum=1"`
	// Path to vendor configuration file or directory containing vendor files.
	// If a directory is specified, all .yaml files in the directory will be processed in lexicographical order.
	BasePath string `yaml:"base_path" json:"base_path" mapstructure:"base_path"`
	// LockFile is the committed vendor materialization lock. Relative paths are
	// resolved from the Atmos base path. It defaults to vendor.lock.yaml.
	LockFile string `yaml:"lock_file,omitempty" json:"lock_file,omitempty" mapstructure:"lock_file"`
	// List configuration for vendor list output.
	List ListConfig `yaml:"list,omitempty" json:"list,omitempty" mapstructure:"list"`
	// Retry configuration for vendor operations (global default).
	Retry *RetryConfig `yaml:"retry,omitempty" json:"retry,omitempty" mapstructure:"retry"`
	// Update configures selection and execution policy for `atmos vendor update`.
	Update VendorUpdateConfig `yaml:"update,omitempty" json:"update,omitempty" mapstructure:"update"`
	// CI configures optional CI-only publishing and reporting for vendor updates.
	CI VendorCIConfig `yaml:"ci,omitempty" json:"ci,omitempty" mapstructure:"ci"`
	// Lock configures how `atmos vendor pull` reacts to vendor.lock.yaml drift.
	Lock VendorLockConfig `yaml:"lock,omitempty" json:"lock,omitempty" mapstructure:"lock"`
	// Identity is the default Atmos Auth identity for vendored sources that do not name their own.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
}

type ChromaStyle struct {
	Color string `yaml:"color,omitempty" json:"color,omitempty" mapstructure:"color"`
}

type ListConfig struct {
	// Format specifies the output format (table, json, csv)
	// If empty, defaults to table format
	Format  string             `yaml:"format" json:"format" mapstructure:"format" validate:"omitempty,oneof=table json csv"`
	Columns []ListColumnConfig `yaml:"columns" json:"columns" mapstructure:"columns"`
}

type ListColumnConfig struct {
	Name  string `yaml:"name" json:"name" mapstructure:"name"`
	Value string `yaml:"value" json:"value" mapstructure:"value"`
	Width int    `yaml:"width,omitempty" json:"width,omitempty" mapstructure:"width"`
}

// TopLevelListConfig holds command-specific list configurations.
// This is a top-level configuration that separates settings for different list commands.
type TopLevelListConfig struct {
	// Components configures the "atmos list components" command output.
	// Shows unique component definitions (deduplicated across stacks).
	Components ListConfig `yaml:"components,omitempty" json:"components,omitempty" mapstructure:"components"`

	// Instances configures the "atmos list instances" command output.
	// Shows component instances (one entry per component+stack pair).
	Instances ListConfig `yaml:"instances,omitempty" json:"instances,omitempty" mapstructure:"instances"`

	// Stacks configures the "atmos list stacks" command output.
	Stacks ListConfig `yaml:"stacks,omitempty" json:"stacks,omitempty" mapstructure:"stacks"`

	// ErrorMode is the project-wide default for the `list` commands' (`list stacks`,
	// `list components`, `list settings`, `list affected`) `--error-mode` flag: how to handle
	// a recoverable per-value YAML function error (e.g. a Terraform backend that has not been
	// provisioned yet). Values: "strict", "warn" (default), "silent". An explicit --error-mode
	// flag or ATMOS_LIST_ERROR_MODE env var overrides this.
	ErrorMode string `yaml:"error_mode,omitempty" json:"error_mode,omitempty" mapstructure:"error_mode"`
}
