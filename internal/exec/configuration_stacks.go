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
	explicitTags bool
	values       map[string]any
	conversions  map[string]func(any, bool) (any, error)
	delims       delimiters.Delimiters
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
	if bound.deferredInput(value, inputs.delims) {
		convertValue := bound.afterEvaluation(value, inputs.delims)
		if !overridden {
			inputs.conversions[key] = convertValue
		} else if overrides != nil {
			inputs.conversions[key] = overrides.convertSurvivors(convertValue, constraint != "")
		}
		inputs.values[key] = value
		return nil
	}
	return inputs.bindImmediate(bound, value, overrides, overridden)
}

func (inputs boundInputs) bindImmediate(bound stackInputType, value any, overrides inputLayers, overridden bool) error {
	converted, err := bound.convert(value, nil)
	if err != nil && overridden {
		object, ok := value.(map[string]any)
		if !ok || overrides == nil {
			return nil
		}
		projected, survives := overrides.project(object)
		if !survives {
			return nil
		}
		// Component layers supply the replacement values in the subsequent merge.
		converted, err = bound.convert(projected, nil)
	}
	if err != nil {
		return err
	}
	inputs.values[bound.key] = converted
	return nil
}

// A masked !secret has no underlying value available for type conversion.
func (bound stackInputType) afterEvaluation(source any, delims delimiters.Delimiters) func(any, bool) (any, error) {
	mayMask := containsInputString(source, isSecretInput)
	return func(value any, secretsMaskOnly bool) (any, error) {
		if bound.deferredInput(value, delims) {
			return value, nil
		}
		if secretsMaskOnly && mayMask {
			return bound.convert(value, bound.alignSecretSource(source, value))
		}
		return bound.convert(value, nil)
	}
}

// Match authored secret paths to evaluated values after edition-aware !unset
// compaction. A list with an unexplained length change has no reliable paths.
func (bound stackInputType) alignSecretSource(source, value any) any {
	switch src := source.(type) {
	case map[string]any:
		obj, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		aligned := make(map[string]any, len(obj))
		for key, item := range obj {
			aligned[key] = bound.alignSecretSource(src[key], item)
		}
		return aligned
	case []any:
		list, ok := value.([]any)
		if !ok {
			return nil
		}
		if len(src) != len(list) {
			src = slices.DeleteFunc(slices.Clone(src), func(item any) bool {
				return configurationListItemUnset(item, nil, bound.explicitTags)
			})
		}
		if len(src) != len(list) {
			return nil
		}
		aligned := make([]any, len(list))
		for i, item := range list {
			aligned[i] = bound.alignSecretSource(src[i], item)
		}
		return aligned
	}
	return source
}

func isSecretInput(text string) bool {
	if expr, tagged := yamlsource.Decode(text); tagged {
		return expr.Tag == "!secret"
	}
	return strings.HasPrefix(text, "!secret ")
}

// Deferred expressions remain in the structural map until template and YAML evaluation.
func (bound stackInputType) deferredInput(value any, delims delimiters.Delimiters) bool {
	return containsInputString(value, func(s string) bool {
		return delims.Contains(s) || yamlsource.Contains(s) || (!bound.explicitTags && strings.HasPrefix(s, "!"))
	})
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
	explicitTags                       bool
	key, name, encodedType, constraint string
}

func (b stackInputType) convert(input, secretSource any) (any, error) {
	bound, err := convertBoundInput(input, b.encodedType, b.constraint, secretSource)
	if err != nil {
		return nil, fmt.Errorf("%w: stack variable %s has the wrong type for %s: %w", errUtils.ErrPluginInvalidConfig, b.name, b.key, err)
	}
	return bound, nil
}

func inputCTYValue(value any) (cty.Value, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return cty.NilVal, err
	}
	actual, err := ctyjson.ImpliedType(data)
	if err != nil {
		return cty.NilVal, err
	}
	return ctyjson.Unmarshal(data, actual)
}

func convertBoundInput(value any, encodedType, constraint string, secretSource any) (any, error) {
	wanted, err := ctyjson.UnmarshalType([]byte(encodedType))
	if err != nil {
		return nil, err
	}
	source, err := inputCTYValue(value)
	if err != nil {
		return nil, err
	}
	if constraint == "" && source.Type().Equals(wanted) {
		return value, nil
	}
	if secretSource != nil {
		authored, err := inputCTYValue(secretSource)
		if err != nil {
			return nil, err
		}
		source, err = maskSecretLeaves(source, authored)
		if err != nil {
			return nil, err
		}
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

// Carry masks through HCL defaults and conversion as unknown values. A literal
// or environment value equal to the mask still follows its declared type.
func maskSecretLeaves(value, authored cty.Value) (cty.Value, error) {
	mask := cty.StringVal(iolib.GetContext().Masker().Replacement())
	return cty.Transform(value, func(path cty.Path, leaf cty.Value) (cty.Value, error) {
		if leaf.RawEquals(mask) {
			original, err := path.Apply(authored)
			if err == nil && original.Type() == cty.String && !original.IsNull() && isSecretInput(original.AsString()) {
				return cty.DynamicVal, nil
			}
		}
		return leaf, nil
	})
}

func decodeBoundValue(converted cty.Value) (any, error) {
	if !converted.IsKnown() {
		return iolib.GetContext().Masker().Replacement(), nil
	}
	if !converted.IsWhollyKnown() {
		return decodeMaskedCollection(converted)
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

// Decode each converted element, including unknown leaves which JSON cannot represent.
func decodeMaskedCollection(value cty.Value) (any, error) {
	object := value.Type().IsObjectType() || value.Type().IsMapType()
	fields := map[string]any{}
	var elements []any
	for iter := value.ElementIterator(); iter.Next(); {
		key, child := iter.Element()
		decoded, err := decodeBoundValue(child)
		if err != nil {
			return nil, err
		}
		if object {
			fields[key.AsString()] = decoded
		} else {
			elements = append(elements, decoded)
		}
	}
	if object {
		return fields, nil
	}
	return elements, nil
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
func (layers inputLayers) convertSurvivors(convertValue func(any, bool) (any, error), hasDefaults bool) func(any, bool) (any, error) {
	return func(value any, mask bool) (any, error) {
		object, ok := value.(map[string]any)
		if !ok {
			return value, nil
		}
		projected, survives := layers.project(object)
		if !survives && !hasDefaults {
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
	// The component may supply a required attribute absent from the bound object.
	for _, layer := range layers {
		for key := range layer {
			projected[key] = nil
		}
	}
	survives := false
	for key, value := range object {
		children, overridden := layers.children(key)
		if !overridden {
			projected[key] = value
			survives = true
			continue
		}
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
	// A component key removed by !unset may have needed a placeholder for
	// object conversion. Preserve its absence from the evaluated value.
	for _, layer := range layers {
		for key := range layer {
			if _, present := original[key]; !present {
				delete(target, key)
			}
		}
	}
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
