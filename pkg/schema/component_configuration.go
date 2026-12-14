package schema

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// ErrComponentConfigurationCollision prevents dynamic settings from overriding built-in fields.
// Declared here because the host errors package depends on schema through perf.
var ErrComponentConfigurationCollision = errors.New("component configuration key collision")

// ComponentConfiguration enables one separately installed configuration provider.
// The section name is the provider name unless provider overrides it.
type ComponentConfiguration struct {
	Enabled   bool                     `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	Provider  string                   `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"`
	Mode      string                   `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	Discovery ComponentDiscoveryConfig `yaml:"discovery" json:"discovery" mapstructure:"discovery"`
	Options   map[string]any           `yaml:",inline" json:"-" mapstructure:",remain"`
}

// ComponentDiscoveryConfig bounds automatic discovery. Both switches default off.
type ComponentDiscoveryConfig struct {
	Enabled       bool     `yaml:"enabled" json:"enabled" mapstructure:"enabled"`
	IncludedPaths []string `yaml:"included_paths,omitempty" json:"included_paths,omitempty" mapstructure:"included_paths"`
	ExcludedPaths []string `yaml:"excluded_paths,omitempty" json:"excluded_paths,omitempty" mapstructure:"excluded_paths"`
}

// ComponentProviderOption is a provider option the user set explicitly on the command line or in the
// environment. Options the user did not set are absent, so a provider can tell them from false, zero, and empty.
type ComponentProviderOption struct {
	Value any
	// Sensitive values are masked and never logged.
	Sensitive bool
	// FromCLI distinguishes an explicit flag from an environment-derived value.
	FromCLI bool
	// Type and EnvNames retain the declaration for invocation-environment precedence before RPC.
	Type     string
	EnvNames []string
}

// ComponentConfigurationRuntime is an invocation-owned host service. It is not a wire contract.
type ComponentConfigurationRuntime interface {
	Discover(context.Context) (map[string]map[string]any, error)
	Prepare(context.Context, *ConfigAndStacksInfo) (*PreparedComponentConfiguration, error)
}

// ComponentConfigurationIAMProbe is implemented by providers whose configuration
// needs role credentials while it is being evaluated.
type ComponentConfigurationIAMProbe interface {
	ProbeIAM(context.Context, *ConfigAndStacksInfo) (*ComponentIAM, error)
}

// ComponentConfigurationDeferredSource is implemented by providers that can leave a module source
// unresolved until the host has run the hooks that precede the source fetch. Such a hook can create
// the credentials that resolving the source needs. The host calls it once, after those hooks, for a
// preparation whose SourceDeferred is set, and takes the resolved source from the result.
type ComponentConfigurationDeferredSource interface {
	ResolveDeferredSource(context.Context, *ConfigAndStacksInfo) (*PreparedComponentConfiguration, error)
}

// ComponentConfigurationFailureRuntime reports components that a provider discovered but could not
// evaluate. Bulk commands use it to reject every selected broken component before they run any
// infrastructure command. A nil error means the component is healthy or unknown to the provider.
type ComponentConfigurationFailureRuntime interface {
	ComponentFailure(ctx context.Context, stack, component string) error
}

// ComponentConfigurationRevisionRuntime supplies isolated discovery for Git comparisons.
// Providers without this capability must fail affected selection rather than reuse HEAD.
type ComponentConfigurationRevisionRuntime interface {
	ForRevision(root string) (ComponentConfigurationRuntime, error)
}

// ComponentConfigurationValidationRuntime supplies a manifest-reading view that can
// resolve additional imports without changing discovery or preparation inventory.
type ComponentConfigurationValidationRuntime interface {
	ForValidation() ComponentConfigurationRuntime
}

// PreparedComponentConfiguration contains evaluated inputs and literal artifacts.
type PreparedComponentConfiguration struct {
	Sources []ComponentConfigurationSource
	Engine  string
	Source  string
	Inputs  map[string]any
	// SensitiveInputKeys identifies prepared inputs whose values must stay out of generated varfiles.
	SensitiveInputKeys map[string]bool
	BackendType        string
	Backend            map[string]any
	Workspace          string
	Files              []ComponentConfigurationFile
	BackendGenerated   bool
	// Execution is data the host runs; it is nil when the provider adds no hooks or arguments.
	Execution *ComponentExecution
	// TerraformBinary is the executable the unit selects, verified against the one it was discovered with.
	TerraformBinary string
	// Exclusion is set when the provider says this operation must not run the unit.
	Exclusion *ComponentExclusion
	// IgnoredRun is set when an ignore policy matched a failure that left the unit without a resolved
	// source, such as a registry resolution failure. The host ends the run without executing the unit.
	IgnoredRun *ComponentIgnoredRun
	// FeatureFlags are the evaluated feature values of the unit, rendered as strings.
	FeatureFlags map[string]string
	// IAM is a role the host assumes for the component's commands; it is nil when the provider asks for none.
	IAM *ComponentIAM
	// SourceAuthorization is invocation-only registry auth for a same-origin archive.
	SourceAuthorization *SourceAuthorization `json:"-"`
	// PlanArguments are the arguments the reviewed plan operation was evaluated with, kept so a rebuild
	// can evaluate the unit again with the same inputs. Variable values are never stored.
	PlanArguments []string `json:",omitempty"`
	// SourceDeferred is set when the provider left Source as written, because resolving it must wait
	// until the host has run the unit's read-config hooks. The host then asks the provider's
	// ComponentConfigurationDeferredSource for the resolved source. It is never part of a saved plan:
	// a plan is saved only after its source is resolved.
	SourceDeferred bool `json:"-"`
}

// SourceAuthorization is never serialized with a source URL or saved plan.
type SourceAuthorization struct {
	Origin string
	Header string
}

// ComponentIAM is an AWS role a configuration provider asks the host to assume. The host assumes it
// on top of the invocation's credentials and exports the resulting session to the component's commands.
type ComponentIAM struct {
	Role            string
	SessionName     string
	DurationSeconds uint32
	// WebIdentityTokenFile holds the token. Saved-plan bindings keep only this path.
	WebIdentityTokenFile string
	// WebIdentityToken is a literal token. It is a secret and is never serialized.
	WebIdentityToken string `json:"-"`
	// WebIdentityTokenLiteral records that the token was a literal value, so a restored record that
	// has lost it can say why instead of assuming the role without a token.
	WebIdentityTokenLiteral bool
}

// ComponentExclusion records that a unit's exclude block prevents the operation from running.
type ComponentExclusion struct {
	// Actions lists the commands the exclusion applies to.
	Actions []string
}

// ComponentIgnoredRun names the ignore policy that ended preparation of a unit.
type ComponentIgnoredRun struct {
	// Policy is the name of the matching ignore policy.
	Policy string
	// Message is the message of the matching ignore policy.
	Message string
}

// ComponentConfigurationFile must bypass template rendering.
type ComponentConfigurationFile struct {
	Path      string
	Content   []byte
	IfExists  string
	Sensitive bool
	// Mode carries optional POSIX permission bits. Zero selects the host default.
	// The writer clamps it, so a provider cannot request setuid or writable-by-others files.
	Mode uint32
	// UnitFileCopy identifies a literal adjacent unit-file copy, not explicit generation.
	UnitFileCopy bool
}

// ConfigurationOwnedKey is the reserved `settings.configuration` key that marks a Terraform component
// supplied by an enabled configuration provider. Only the stack processor sets it (see
// MarkConfigurationOwnership); a value written in a stack manifest is removed, so free-form user data
// under `settings.configuration` never makes a component provider-owned.
const ConfigurationOwnedKey = "atmos_provider_owned"

// ConfigurationOwned reports whether a configuration provider owns a component's settings. Ownership
// is the stack processor's marker, never the mere presence of `settings.configuration`, which is a
// free-form user section.
func ConfigurationOwned(settings map[string]any) bool {
	configuration, _ := settings["configuration"].(map[string]any)
	owned, _ := configuration[ConfigurationOwnedKey].(bool)
	return owned
}

// ConfigurationRejectedOverrideKey is the reserved `settings.configuration` key that records a
// provider-owned setting, such as a component-level backend, that stack configuration tried to override.
// Stack compilation records it instead of failing, so only the commands that target the component fail.
const ConfigurationRejectedOverrideKey = "atmos_rejected_override"

// RejectedConfigurationOverride returns the provider-owned setting that stack configuration tried to
// override for a component, or an empty string.
func RejectedConfigurationOverride(settings map[string]any) string {
	configuration, _ := settings["configuration"].(map[string]any)
	setting, _ := configuration[ConfigurationRejectedOverrideKey].(string)
	return setting
}

// SelectsConfigurationProvider reports whether an enabled section under `components.terraform`
// selects the named configuration provider.
func (c *AtmosConfiguration) SelectsConfigurationProvider(provider string) bool {
	if c == nil || provider == "" {
		return false
	}
	for section, settings := range c.Components.Terraform.ConfigurationProviders {
		name := section
		if settings.Provider != "" {
			name = settings.Provider
		}
		if settings.Enabled && name == provider {
			return true
		}
	}
	return false
}

// MarkConfigurationOwnership records on a component's merged settings whether a configuration
// provider supplies it. Discovery and provider imports write `settings.configuration.provider`; the
// component is provider-owned only when it is a Terraform component and that provider is enabled in
// this configuration. Any other `settings.configuration` is the user's own data and behaves as it did
// before configuration providers existed; a marker it carries is removed. The configuration map is
// copied before it changes, because merged settings can share it with a cached provider result.
func (c *AtmosConfiguration) MarkConfigurationOwnership(componentType string, settings map[string]any) {
	configuration, ok := settings["configuration"].(map[string]any)
	if !ok {
		return
	}
	provider, _ := configuration["provider"].(string)
	owned := componentType == "terraform" && c.SelectsConfigurationProvider(provider)
	value, marked := configuration[ConfigurationOwnedKey]
	if (owned && value == true) || (!owned && !marked) {
		return
	}
	updated := maps.Clone(configuration)
	if owned {
		updated[ConfigurationOwnedKey] = true
	} else {
		delete(updated, ConfigurationOwnedKey)
	}
	settings["configuration"] = updated
}

// HasComponentDiscovery reports an explicit opt-in without consulting plugins or the filesystem.
func (c *AtmosConfiguration) HasComponentDiscovery() bool {
	for _, provider := range c.Components.Terraform.ConfigurationProviders {
		if provider.Enabled && provider.Discovery.Enabled {
			return true
		}
	}
	return false
}

// AllowsEmptyStackInventory permits discovery-only projects without an authored
// YAML stacks path or include patterns. Configured YAML inventory must not vanish.
func (c *AtmosConfiguration) AllowsEmptyStackInventory() bool {
	return len(c.ScriptStacks) != 0 || c.HasComponentDiscovery() && c.Stacks.BasePath == "" && len(c.Stacks.IncludedPaths) == 0
}

// MarshalJSON preserves dynamic provider sections beside built-in Terraform settings.
//
//nolint:gocritic // Value receiver preserves encoding when Terraform is held in an interface.
func (c Terraform) MarshalJSON() ([]byte, error) {
	type plain Terraform
	return marshalConfiguration(plain(c), c.ConfigurationProviders)
}

// MarshalJSON preserves provider-owned settings without adding a host-specific options wrapper.
//
//nolint:gocritic // Value receiver preserves encoding when Terraform is held in an interface.
func (c ComponentConfiguration) MarshalJSON() ([]byte, error) {
	type plain ComponentConfiguration
	return marshalConfiguration(plain(c), c.Options)
}

func marshalConfiguration[T any](base any, extras map[string]T) ([]byte, error) {
	raw, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	reserved := jsonFieldNames(reflect.TypeOf(base))
	for name, value := range extras {
		// Check declared names too: omitempty drops an empty built-in field from result.
		if _, exists := result[name]; exists || reserved[name] {
			return nil, fmt.Errorf("%w: configuration key %s", ErrComponentConfigurationCollision, name)
		}
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		result[name] = data
	}
	return json.Marshal(result)
}

// jsonFieldNames returns the JSON names a struct type declares, including names
// that omitempty would leave out of an encoded value.
func jsonFieldNames(t reflect.Type) map[string]bool {
	names := map[string]bool{}
	if t.Kind() != reflect.Struct {
		return names
	}
	for i := range t.NumField() {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		switch {
		case name == "-":
			continue
		case name == "" && field.Anonymous:
			for embedded := range jsonFieldNames(field.Type) {
				names[embedded] = true
			}
		case name == "" && field.IsExported():
			names[field.Name] = true
		case name != "":
			names[name] = true
		}
	}
	return names
}
