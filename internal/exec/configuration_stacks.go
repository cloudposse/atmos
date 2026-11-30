package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/zclconf/go-cty/cty/convert"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/santhosh-tekuri/jsonschema/v5"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Discovered definitions are literal provider inventory data, so static inspection
// (for example scoped `atmos auth validate`) includes them as well.
func init() {
	mergeStaticStacks = mergeConfigurationStacks
}

// mergeConfigurationStacks feeds provider definitions through the ordinary stack compiler.
// The invocation-owned provider retains the caller's cancellation scope.
func mergeConfigurationStacks(config *schema.AtmosConfiguration, stacks map[string]any, raw map[string]map[string]any, contexts AllStacksDeferredContexts) error {
	if config.ComponentConfigurations == nil {
		return nil
	}
	discovered, err := config.ComponentConfigurations.Discover(context.Background())
	if err != nil {
		return err
	}
	for name, definition := range discovered {
		for file, value := range stacks {
			existing, _ := value.(map[string]any)
			if file == name || existing["name"] == name {
				return errUtils.Build(errUtils.ErrDuplicatePluginExtension).
					WithExplanationf("A discovered stack is named `%s`, which is already a stack defined in the stack manifests.", name).
					WithContext("stack", name).
					WithHintf("Rename the stack manifest `%s`, or move the discovered units to a different directory so their derived stack name differs.", name).
					Err()
			}
		}
		processed, deferred, err := ProcessStackConfig(config, config.StacksBaseAbsolutePath, config.TerraformDirAbsolutePath, config.HelmfileDirAbsolutePath, config.PackerDirAbsolutePath, config.AnsibleDirAbsolutePath, filepath.Join(config.StacksBaseAbsolutePath, name+".yaml"), definition, false, true, "", map[string]map[string][]string{}, map[string]map[string]any{}, false)
		if err != nil {
			return err
		}
		stacks[name], raw[name], contexts[name] = processed, definition, deferred
	}
	return nil
}

// markConfigurationBackendOverrides passes the component's own backend layers to the
// configuration package before normalization discards their origin. Global backends remain
// allowed; the provider replaces them during preparation. A rejected override is recorded on the
// component's settings rather than failing the stack, so only the commands that target the
// component fail and every other component keeps working.
func markConfigurationBackendOverrides(result *ComponentProcessorResult, settings map[string]any) {
	defer perf.Track(nil, "exec.markConfigurationBackendOverrides")()

	configuration.MarkBackendOverrides(
		settings,
		configuration.BackendLayer{Type: result.BaseComponentBackendType, Settings: result.BaseComponentBackendSection},
		configuration.BackendLayer{Type: result.ComponentBackendType, Settings: result.ComponentBackendSection},
	)
}

// backendLayers are the component-level backend layers that backend normalization merges.
type backendLayers struct {
	baseType, componentType       string
	baseSection, componentSection map[string]any
}

// componentBackendLayers returns the component-level backend layers to normalize. For a component whose
// override was rejected (see markConfigurationBackendOverrides), they are dropped: the override never
// applies, and normalizing it, for example a backend_type without its options, could fail the whole stack
// instead of only the commands that target the component.
func componentBackendLayers(result *ComponentProcessorResult, settings map[string]any) backendLayers {
	if schema.RejectedConfigurationOverride(settings) != "" {
		return backendLayers{}
	}
	return backendLayers{
		baseType: result.BaseComponentBackendType, baseSection: result.BaseComponentBackendSection,
		componentType: result.ComponentBackendType, componentSection: result.ComponentBackendSection,
	}
}

// validateDiscoveredManifests adapts the configuration package's manifest validation
// to the stack processor's compiled-schema cache.
func validateDiscoveredManifests(config *schema.AtmosConfiguration, schemaPath string) ([]string, error) {
	if config.ComponentConfigurations == nil {
		return nil, nil
	}
	discovered, err := config.ComponentConfigurations.Discover(context.Background())
	if err != nil {
		return nil, err
	}
	return configuration.ValidateDiscoveredManifests(discovered, func() (*jsonschema.Schema, error) {
		return compiledManifestSchema(schemaPath)
	})
}

// compiledManifestSchema shares the stack processor's compiled-schema cache.
func compiledManifestSchema(path string) (*jsonschema.Schema, error) {
	if compiled, found := getCachedCompiledSchema(path); found {
		return compiled, nil
	}
	compiled, err := configuration.CompileManifestSchema(path)
	if err != nil {
		return nil, err
	}
	cacheCompiledSchema(path, compiled)
	return compiled, nil
}

// importConfigurationComponents routes configured provider schemes before YAML or
// remote-source resolution. The provider's units come back as a manifest fragment that
// joins the importing manifest, so they are components of the importing stack.
func importConfigurationComponents(config *schema.AtmosConfiguration, uri string, declaration *schema.StackImport, loadOptions *StackLoadOptions) (map[string]any, bool, error) {
	return configuration.ImportComponents(config, uri, declaration, loadOptions != nil && loadOptions.StaticOnly)
}

func providerInputVars(config *schema.AtmosConfiguration, opts *ComponentProcessorOptions, result *ComponentProcessorResult) (map[string]any, error) {
	settings, _ := result.ComponentSettings["configuration"].(map[string]any)
	provider, _ := settings["provider"].(string)
	bindings, ok := settings["stack_variable_inputs"].(map[string]any)
	if !ok || opts.ComponentType != "terraform" || !config.SelectsConfigurationProvider(provider) {
		return opts.GlobalVars, nil
	}
	inputs := make(map[string]any, len(bindings))
	for key, raw := range bindings {
		binding, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: invalid binding for %s", errUtils.ErrPluginInvalidConfig, key)
		}
		name, _ := binding["name"].(string)
		value, found := lookupBindingValue(opts.GlobalVars, binding, name)
		if !found {
			if hasComponentVar(result, key) {
				continue
			}
			return nil, fmt.Errorf("%w: missing stack variable %s for input %s", errUtils.ErrPluginInvalidConfig, name, key)
		}
		if typ, typed := binding["type"].(string); typed {
			converted, err := convertBoundInput(value, typ)
			if err != nil {
				return nil, fmt.Errorf("%w: stack variable %s has the wrong type for %s", errUtils.ErrPluginInvalidConfig, name, key)
			}
			value = converted
		}
		inputs[key] = value
	}
	return inputs, nil
}

// Preserve deferred Atmos expressions until normal template and YAML evaluation.
func convertBoundInput(value any, encodedType string) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(data, []byte("{{")) || bytes.Contains(data, []byte(`"!`)) {
		return value, nil
	}
	wanted, err := ctyjson.UnmarshalType([]byte(encodedType))
	if err != nil {
		return nil, err
	}
	actual, err := ctyjson.ImpliedType(data)
	if err != nil {
		return nil, err
	}
	if actual.Equals(wanted) {
		return value, nil
	}
	source, err := ctyjson.Unmarshal(data, actual)
	if err != nil {
		return nil, err
	}
	converted, err := convert.Convert(source, wanted)
	if err != nil {
		return nil, err
	}
	result, err := ctyjson.Marshal(converted, converted.Type())
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(result))
	decoder.UseNumber()
	var bound any
	err = decoder.Decode(&bound)
	return bound, err
}

func hasComponentVar(result *ComponentProcessorResult, key string) bool {
	_, overridden := result.ComponentOverridesVars[key]
	_, base := result.BaseComponentVars[key]
	_, local := result.ComponentVars[key]
	return overridden || base || local
}

func lookupBindingValue(vars, binding map[string]any, name string) (any, bool) {
	if v, ok := vars[name]; ok {
		return v, true
	}
	v, ok := binding["default"]
	return v, ok
}
