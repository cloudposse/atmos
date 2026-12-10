package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/deferred"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	u "github.com/cloudposse/atmos/pkg/utils"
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

type boundInputs struct {
	values       map[string]any
	conversions  map[string]func(any, bool) (any, error)
	delims       delimiters.Delimiters
	explicitTags bool
}

func providerInputVars(config *schema.AtmosConfiguration, opts *ComponentProcessorOptions, result *ComponentProcessorResult, effectiveSettings map[string]any) (boundInputs, error) {
	settings, _ := effectiveSettings["configuration"].(map[string]any)
	provider, _ := settings["provider"].(string)
	bindings, ok := settings["stack_variable_inputs"].(map[string]any)
	if !ok || opts.ComponentType != "terraform" || !config.SelectsConfigurationProvider(provider) {
		return boundInputs{values: opts.GlobalVars}, nil
	}
	delims, err := bindingDelimiters(config, effectiveSettings)
	if err != nil {
		return boundInputs{}, err
	}
	explicitTags, err := u.ExplicitYAMLTags(config)
	if err != nil {
		return boundInputs{}, err
	}
	inputs := boundInputs{
		values:       make(map[string]any, len(bindings)),
		conversions:  make(map[string]func(any, bool) (any, error)),
		delims:       delims,
		explicitTags: explicitTags,
	}
	for key, raw := range bindings {
		binding, ok := raw.(map[string]any)
		if !ok {
			return boundInputs{}, fmt.Errorf("%w: invalid binding for %s", errUtils.ErrPluginInvalidConfig, key)
		}
		if err := inputs.bind(key, binding, opts.GlobalVars, result); err != nil {
			return boundInputs{}, err
		}
	}
	return inputs, nil
}

// Bindings are rendered in the component template pass, whose settings may
// replace the project delimiters (including an explicit reset to defaults).
func bindingDelimiters(config *schema.AtmosConfiguration, settings map[string]any) (delimiters.Delimiters, error) {
	section, _ := settings["templates"].(map[string]any)
	templateSettings, _ := section["settings"].(map[string]any)
	if raw, ok := templateSettings["delimiters"]; ok {
		configured, err := convertRawDelimitersToStringSlice(raw)
		if err != nil {
			return delimiters.Delimiters{}, err
		}
		return delimiters.Parse(configured)
	}
	return delimiters.Parse(config.Templates.Settings.Delimiters)
}

func (inputs boundInputs) bind(key string, binding, vars map[string]any, result *ComponentProcessorResult) error {
	layers := inputLayers{result.BaseComponentVars, result.ComponentVars, result.ComponentOverridesVars}
	overrides, overridden := layers.children(key)
	name, _ := binding["name"].(string)
	value, found := lookupBindingValue(vars, binding, name)
	if !found {
		if overridden {
			return nil
		}
		return fmt.Errorf("%w: missing stack variable %s for input %s", errUtils.ErrPluginInvalidConfig, name, key)
	}
	typ, typed := binding["type"].(string)
	if !typed {
		inputs.values[key] = value
		return nil
	}
	constraint, _ := binding["type_constraint"].(string)
	bound := stackInputType{key: key, name: name, encodedType: typ, constraint: constraint, explicitTags: inputs.explicitTags}
	if deferredInput(value, inputs.delims) {
		convertValue := bound.afterEvaluation(value, inputs.delims)
		if !overridden {
			inputs.conversions[key] = convertValue
		} else if overrides != nil {
			inputs.conversions[key] = overrides.convertSurvivors(convertValue)
		}
		inputs.values[key] = value
		return nil
	}
	converted, err := bound.convert(value)
	if err != nil {
		if overridden {
			return nil
		}
		return err
	}
	inputs.values[key] = converted
	return nil
}

// A masked !secret has no underlying value available for type conversion.
func (bound stackInputType) afterEvaluation(source any, delims delimiters.Delimiters) func(any, bool) (any, error) {
	return func(value any, secretsMaskOnly bool) (any, error) {
		if deferredInput(value, delims) {
			return value, nil
		}
		converted, err := bound.convert(value)
		if err != nil && secretsMaskOnly {
			// A null stands in for the unknown secret during validation only.
			// Preserve the mask if the remaining value satisfies the constraint.
			probe := bound.nullMaskedSecrets(source, value, iolib.GetContext().Masker().Replacement())
			if _, probeErr := bound.convert(probe); probeErr == nil {
				return value, nil
			}
		}
		return converted, err
	}
}

func (bound stackInputType) nullMaskedSecrets(source, value any, mask string) any {
	switch src := source.(type) {
	case string:
		if isMaskedSecretInput(src, value, mask) {
			return nil
		}
	case map[string]any:
		if obj, ok := value.(map[string]any); ok {
			probe := make(map[string]any, len(obj))
			for key, v := range obj {
				probe[key] = bound.nullMaskedSecrets(src[key], v, mask)
			}
			return probe
		}
	case []any:
		if list, ok := value.([]any); ok {
			return bound.nullMaskedList(src, list, mask)
		}
	}
	return value
}

func (bound stackInputType) nullMaskedList(source, list []any, mask string) []any {
	if len(source) != len(list) {
		// Skipped tags remain deferred. For an evaluated list, align the original
		// secret positions using the same edition-aware !unset rule as evaluation.
		source = slices.DeleteFunc(slices.Clone(source), func(item any) bool {
			return configurationListItemUnset(item, nil, bound.explicitTags)
		})
	}
	if len(source) != len(list) {
		return list
	}
	probe := make([]any, len(list))
	for i, v := range list {
		probe[i] = bound.nullMaskedSecrets(source[i], v, mask)
	}
	return probe
}

func isMaskedSecretInput(source string, value any, mask string) bool {
	if value != mask {
		return false
	}
	if expr, tagged := yamlsource.Decode(source); tagged {
		return expr.Tag == "!secret"
	}
	return strings.HasPrefix(source, "!secret ")
}

// Deferred expressions remain in the structural map until template and YAML evaluation.
func deferredInput(value any, delims delimiters.Delimiters) bool {
	return containsInputString(value, func(s string) bool { return delims.Contains(s) || strings.HasPrefix(s, "!") })
}

func containsInputString(value any, matches func(string) bool) bool {
	switch v := value.(type) {
	case string:
		return matches(v)
	case map[string]any:
		for _, child := range v {
			if containsInputString(child, matches) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if containsInputString(child, matches) {
				return true
			}
		}
	}
	return false
}

type stackInputType struct {
	key, name, encodedType, constraint string
	explicitTags                       bool
}

func (b stackInputType) convert(input any) (any, error) {
	bound, err := convertBoundInput(input, b.encodedType, b.constraint)
	if err != nil {
		return nil, fmt.Errorf("%w: stack variable %s has the wrong type for %s: %w", errUtils.ErrPluginInvalidConfig, b.name, b.key, err)
	}
	return bound, nil
}

func convertBoundInput(value any, encodedType, constraint string) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	wanted, err := ctyjson.UnmarshalType([]byte(encodedType))
	if err != nil {
		return nil, err
	}
	actual, err := ctyjson.ImpliedType(data)
	if err != nil {
		return nil, err
	}
	if constraint == "" && actual.Equals(wanted) {
		return value, nil
	}
	source, err := ctyjson.Unmarshal(data, actual)
	if err != nil {
		return nil, err
	}
	source, err = applyInputDefaults(source, constraint)
	if err != nil {
		return nil, err
	}
	converted, err := convert.Convert(source, wanted)
	if err != nil {
		return nil, err
	}
	return decodeBoundValue(converted)
}

func decodeBoundValue(converted cty.Value) (any, error) {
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

// Apply HCL's defaults before conversion, including defaults nested inside collections.
func applyInputDefaults(value cty.Value, constraint string) (cty.Value, error) {
	if constraint == "" {
		return value, nil
	}
	expr, diags := hclsyntax.ParseExpression([]byte(constraint), "type_constraint", hcl.InitialPos)
	if diags.HasErrors() {
		return cty.NilVal, diags
	}
	_, defaults, diags := typeexpr.TypeConstraintWithDefaults(expr)
	if diags.HasErrors() {
		return cty.NilVal, diags
	}
	if defaults != nil {
		value = defaults.Apply(value)
	}
	return value, nil
}

// inputLayers are the component values merged above a bound stack input.
type inputLayers []map[string]any

// A non-object at any layer replaces the original subtree completely.
func (layers inputLayers) children(key string) (inputLayers, bool) {
	var children inputLayers
	for _, layer := range layers {
		value, exists := layer[key]
		if !exists {
			continue
		}
		object, ok := value.(map[string]any)
		if !ok {
			return nil, true
		}
		children = append(children, object)
	}
	return children, len(children) > 0
}

// Convert a projection with null placeholders for authored fields. Placeholders
// satisfy object shape checks without coercing replacement values. Restore the
// original fields afterwards, including extra keys outside the binding type.
func (layers inputLayers) convertSurvivors(convertValue func(any, bool) (any, error)) func(any, bool) (any, error) {
	return func(value any, mask bool) (any, error) {
		object, ok := value.(map[string]any)
		if !ok {
			return value, nil
		}
		projected, survives := layers.project(object)
		if !survives {
			return value, nil
		}
		converted, err := convertValue(projected, mask)
		if err != nil {
			return nil, err
		}
		if target, ok := converted.(map[string]any); ok {
			layers.restore(target, object)
		}
		return converted, nil
	}
}

func (layers inputLayers) project(object map[string]any) (map[string]any, bool) {
	projected := make(map[string]any, len(object))
	survives := false
	for key, value := range object {
		children, overridden := layers.children(key)
		if !overridden {
			projected[key] = value
			survives = true
			continue
		}
		projected[key] = nil
		if nested, ok := value.(map[string]any); ok && children != nil {
			if child, kept := children.project(nested); kept {
				projected[key] = child
				survives = true
			}
		}
	}
	return projected, survives
}

func (layers inputLayers) restore(target, original map[string]any) {
	for key, value := range original {
		children, overridden := layers.children(key)
		if !overridden {
			continue
		}
		child, converted := target[key].(map[string]any)
		source, nested := value.(map[string]any)
		if children != nil && converted && nested {
			children.restore(child, source)
		} else {
			target[key] = value
		}
	}
}

func lookupBindingValue(vars, binding map[string]any, name string) (any, bool) {
	if v, ok := vars[name]; ok {
		return v, true
	}
	v, ok := binding["default"]
	return v, ok
}

func applyResolvedInputTypes(info *schema.ConfigAndStacksInfo, sections []string) error {
	contexts, _ := info.DeferredMergeContexts.(ComponentDeferredContexts)
	ctx := contexts["vars"]
	if ctx == nil || len(ctx.FieldConversions) == 0 || !deferred.IsSectionRequired(sections, "vars") {
		return nil
	}
	vars, _ := info.ComponentSection["vars"].(map[string]any)
	for key, convertInput := range ctx.FieldConversions {
		value, ok := vars[key]
		if !ok {
			continue
		}
		converted, err := convertInput(value, info.SecretsMaskOnly)
		if err != nil {
			return err
		}
		vars[key] = converted
	}
	return nil
}
