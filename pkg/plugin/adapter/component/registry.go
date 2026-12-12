// Package component adapts native configuration services without replacing component engines.
package component

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/protobuf/proto"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	"github.com/cloudposse/atmos/pkg/plugin/manifest"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

// Registry is an immutable invocation-local collection of configuration providers.
// It never mutates the global component execution registry.
type Registry struct{ providers map[string]*Provider }

// Provider owns the verified definition of one configuration provider.
type Provider struct {
	importFields                                                  map[string]bool
	name, componentType, owner, directory, executable, schemaPath string
	expected                                                      *pluginv1.DescribeResponse
	timeout                                                       time.Duration
	capabilities                                                  map[string]bool
	schema                                                        *jsonschema.Schema
}

// NewRegistry validates the entire batch before making any provider available.
func NewRegistry(activations []*extension.Activation) (*Registry, error) {
	defer perf.Track(nil, "componentadapter.NewRegistry")()

	result := &Registry{providers: make(map[string]*Provider)}
	for _, activation := range activations {
		if err := result.add(activation); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (r *Registry) add(activation *extension.Activation) error {
	if err := validateActivation(activation); err != nil {
		return err
	}
	componentType := activation.Metadata["component_type"].(string)
	schemaPath := activation.Metadata["schema"].(string)
	fields := map[string]bool{}
	if items, ok := activation.Metadata["import_fields"].([]any); ok {
		for _, item := range items {
			fields[item.(string)] = true
		}
	}
	if existing := r.providers[activation.Name]; existing != nil {
		if !existing.sameOwner(activation, componentType, schemaPath) || existing.capabilities[activation.Capability] {
			return fmt.Errorf("%w: configuration provider %s", errUtils.ErrDuplicatePluginExtension, activation.Name)
		}
		existing.capabilities[activation.Capability] = true
		if len(fields) > 0 {
			existing.importFields = fields
		}
		return nil
	}
	compiled, err := extension.CompileSchema(activation.Directory, schemaPath)
	if err != nil {
		return err
	}
	r.providers[activation.Name] = &Provider{
		name: activation.Name, componentType: componentType, owner: activation.Package, directory: activation.Directory,
		executable: activation.Executable, schemaPath: schemaPath, timeout: activation.Timeout,
		expected: proto.Clone(activation.Description).(*pluginv1.DescribeResponse), schema: compiled,
		capabilities: map[string]bool{activation.Capability: true}, importFields: fields,
	}
	return nil
}

func validateActivation(activation *extension.Activation) error {
	if activation == nil || !extension.IsComponent(activation.Capability) || activation.Name == "" || activation.Package == "" || activation.Executable == "" || activation.Description == nil {
		return errUtils.ErrPluginInvalidConfig
	}
	if err := extension.ValidateComponent(activation.Binding); err != nil {
		return err
	}
	if !declaresCapability(activation) {
		return errUtils.ErrPluginProtocol
	}
	return nil
}

func declaresCapability(activation *extension.Activation) bool {
	if activation.Description.PluginName != activation.Package {
		return false
	}
	exported, versioned := false, false
	for _, item := range activation.Description.Exports {
		if item.GetService() == activation.Capability && item.GetKind() == activation.Name {
			exported = true
		}
	}
	version := manifest.HostContractVersion(activation.Capability)
	for _, service := range activation.Description.Services {
		if service.GetService() == activation.Capability && service.GetMin() == version && service.GetMax() == version {
			versioned = true
		}
	}
	return exported && versioned
}

func (p *Provider) sameOwner(a *extension.Activation, componentType, schemaPath string) bool {
	return p.owner == a.Package && p.directory == a.Directory && p.executable == a.Executable &&
		p.componentType == componentType && p.schemaPath == schemaPath && p.timeout == a.Timeout && proto.Equal(p.expected, a.Description)
}

// Get looks up a configuration provider by export name.
//
//nolint:lintroller // Pure lookup or validation; exempt from performance tracking.
func (r *Registry) Get(name string) (*Provider, bool) {
	if r == nil {
		return nil, false
	}
	provider, ok := r.providers[name]
	return provider, ok
}

// Names returns a deterministic copy of the registered provider names.
//
//nolint:lintroller // Pure lookup or validation; exempt from performance tracking.
func (r *Registry) Names() []string {
	if r == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(r.providers))
}

// Supports reports an independently negotiated configuration capability.
//
//nolint:lintroller // Pure lookup or validation; exempt from performance tracking.
func (p *Provider) Supports(capability string) bool { return p.capabilities[capability] }

// ComponentType identifies the component family this provider supplies.
//
//nolint:lintroller // Pure lookup or validation; exempt from performance tracking.
func (p *Provider) ComponentType() string { return p.componentType }

// ValidateSettings checks provider settings without starting its executable.
//
//nolint:lintroller // Pure lookup or validation; exempt from performance tracking.
func (p *Provider) ValidateSettings(settings map[string]any) error {
	if err := p.schema.Validate(settings); err != nil {
		// Schema diagnostics can contain secret field values; report only the keys involved.
		return p.settingsError(err)
	}
	return nil
}

func (p *Provider) validateConfiguration(value *pluginv1.ComponentValue) error {
	settings := map[string]any{}
	if value != nil {
		var err error
		settings, err = settingsObject(value)
		if err != nil {
			return err
		}
	}
	return p.ValidateSettings(settings)
}

// settingsObject decodes a known provider-settings object only for local schema
// validation. The original typed envelope and sensitivity paths travel unchanged
// to the plugin; resolved component inputs are not converted to JSON here.
func settingsObject(encoded *pluginv1.ComponentValue) (map[string]any, error) {
	valueType, err := ctyjson.UnmarshalType(encoded.TypeJson)
	if err != nil {
		return nil, errUtils.ErrPluginInvalidConfig
	}
	value, err := msgpack.Unmarshal(encoded.Msgpack, valueType)
	if err != nil {
		return nil, errUtils.ErrPluginInvalidConfig
	}
	data, err := ctyjson.Marshal(value, valueType)
	if err != nil {
		return nil, errUtils.ErrPluginInvalidConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var settings map[string]any
	if err := decoder.Decode(&settings); err != nil || settings == nil {
		return nil, errUtils.ErrPluginInvalidConfig
	}
	return settings, nil
}

// SupportsImportField reports which bound import options this provider understands.
func (p *Provider) SupportsImportField(name string) bool {
	defer perf.Track(nil, "component.Provider.SupportsImportField")()
	return p.importFields[name]
}
