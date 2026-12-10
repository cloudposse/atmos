// https://github.com/mikefarah/yq
// https://mikefarah.gitbook.io/yq
// https://mikefarah.gitbook.io/yq/recipes
// https://mikefarah.gitbook.io/yq/operators/pipe

package utils

import (
	"fmt"
	"strings"

	"github.com/mikefarah/yq/v4/pkg/yqlib"
	logging "gopkg.in/op/go-logging.v1"
	yaml "gopkg.in/yaml.v3"

	atmosyq "github.com/cloudposse/atmos/internal/yq"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// yqLoggerLevel computes the yq logger level for the given Atmos
// configuration, without applying it. Non-Trace log levels silence yq's
// internal diagnostics; Trace restores yq's default verbosity (Debug) so
// users asking for everything see everything, forwarded through the Atmos
// logger. Callers apply the result via atmosyq.WithEvaluationLevel so the
// level stays fixed for the whole evaluation it governs, rather than
// setting it as a standalone side effect a concurrent caller could change
// mid-evaluation.
func yqLoggerLevel(atmosConfig *schema.AtmosConfiguration) logging.Level {
	if atmosConfig != nil && atmosConfig.Logs.Level == LogLevelTrace {
		return logging.DEBUG
	}
	return atmosyq.SilentLevel
}

// EvaluateYqExpression applies yq to data and decodes the result as Go values,
// preserving ambiguous scalar strings and returning nil for an empty-string result.
func EvaluateYqExpression(atmosConfig *schema.AtmosConfiguration, data any, yq string) (any, error) {
	defer perf.Track(atmosConfig, "utils.EvaluateYqExpression")()

	// The result is decoded to Go values, which drops custom tags. Show transported function
	// sources as their ordinary expressions so a skipped function keeps its tag name.
	yamlData, err := ConvertToYAML(yamlsource.Display(data))
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: failed to convert data to YAML: %w", err)
	}

	return evaluateYqData(atmosConfig, yamlData, yq, false)
}

// evaluateYqData runs yq over yamlData and decodes the result as Go values. With keepSources,
// each explicit YAML function tag in the result becomes a function source again, so output
// restores the tag; see EvaluateYqExpressionWithSources.
func evaluateYqData(atmosConfig *schema.AtmosConfiguration, yamlData string, yq string, keepSources bool) (any, error) {
	result, err := evaluateYqToYAML(atmosConfig, yamlData, yq)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: %w", err)
	}

	trimmedResult := strings.TrimSpace(result)

	// Handle scalar strings that could be misinterpreted by the YAML parser.
	// When yq returns an unquoted scalar, special characters like trailing
	// colons can cause the YAML parser to misinterpret the value as a map.
	// E.g., "arn:aws:secretsmanager:...::password::" would become {"password:": null}.
	if isScalarString(trimmedResult) {
		return trimmedResult, nil
	}

	var node yaml.Node
	err = yaml.Unmarshal([]byte(result), &node)
	if err != nil {
		if !strings.Contains(trimmedResult, "\n") {
			return trimmedResult, nil
		}
		return nil, fmt.Errorf("EvaluateYqExpression: failed to unmarshal result: %w", err)
	}

	// Check if the YAML parser misinterpreted a scalar string as a map.
	// This happens when the string contains colons that look like YAML map syntax.
	if isMisinterpretedScalar(&node, trimmedResult) {
		return trimmedResult, nil
	}

	return decodeYqNode(&node, trimmedResult, keepSources)
}

// decodeYqNode decodes a parsed yq result as Go values. The result text, trimmedResult, is
// returned as is when it cannot be decoded as one value.
func decodeYqNode(node *yaml.Node, trimmedResult string, keepSources bool) (any, error) {
	if keepSources {
		if err := tagsToSources(node); err != nil {
			return nil, fmt.Errorf("EvaluateYqExpression: %w", err)
		}
	}

	processYAMLNode(node)
	resultBytes, err := yaml.Marshal(node)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: failed to marshal processed node: %w", err)
	}

	// Decode with the public decoder: the input shows transported sources as text, so a function
	// tag in the result came from a yamlsource.Unevaluated value and returns as one. With
	// keepSources, the result holds sources (see EvaluateYqExpressionWithSources), which the
	// public decoder would turn into Unevaluated values, so the internal decoder keeps them.
	var res any
	if keepSources {
		res, err = UnmarshalYAMLFromFile[any](&schema.AtmosConfiguration{}, string(resultBytes), "")
	} else {
		res, err = UnmarshalYAML[any](string(resultBytes))
	}
	if err != nil {
		if !strings.Contains(trimmedResult, "\n") {
			return trimmedResult, nil
		}
		return nil, fmt.Errorf("EvaluateYqExpression: failed to convert YAML to Go type: %w", err)
	}

	// An empty-string scalar result is reported as nil, matching the documented behavior of YQ default
	// value expressions such as `.key // ""`.
	if str, ok := res.(string); ok && str == "" {
		return nil, nil
	}

	return res, nil
}

// evaluateYqToYAML runs the yq expression over yamlText and returns the
// resulting YAML text as yq printed it, without decoding it into Go values.
// Callers that splice the result straight back into a YAML node tree (the
// tag-preserving !include path) rely on this: a custom tag in the input, such
// as a CloudFormation `!Ref`, survives the round trip, which a decode to `any`
// would silently drop.
func evaluateYqToYAML(atmosConfig *schema.AtmosConfiguration, yamlText string, yq string) (string, error) {
	defer perf.Track(atmosConfig, "utils.evaluateYqToYAML")()

	atmosyq.InitExpressionParser()

	evaluator := yqlib.NewStringEvaluator()

	// UnwrapScalar must stay false: with it enabled yq prints scalar results as bare text, which strips
	// the quotes from strings such as "068007702576". Re-parsing that bare text as YAML then resolves it
	// to a float64 (6.8007702576e+10), losing the leading zero and the original type. With it disabled
	// the YAML encoder keeps type-ambiguous strings quoted, so they round-trip as strings, while
	// integers and floats are printed as plain numbers and keep their types.
	pref := yqlib.YamlPreferences{
		Indent:                      2,
		ColorsEnabled:               false,
		LeadingContentPreProcessing: true,
		PrintDocSeparators:          true,
		UnwrapScalar:                false,
		EvaluateTogether:            false,
	}

	encoder := yqlib.NewYamlEncoder(pref)
	decoder := yqlib.NewYamlDecoder(pref)

	var result string
	var err error
	atmosyq.WithEvaluationLevel(yqLoggerLevel(atmosConfig), func() {
		result, err = evaluator.Evaluate(yq, yamlText, encoder, decoder)
	})
	if err != nil {
		return "", fmt.Errorf("failed to evaluate YQ expression '%s': %w", yq, err)
	}
	return result, nil
}

// isScalarString checks if the yq result appears to be a simple scalar string value
// that should not be parsed as YAML. This handles edge cases where the YAML parser
// would misinterpret the string (e.g., strings ending with colons).
func isScalarString(s string) bool {
	// Handle strings starting with # (comments would be stripped by YAML parser).
	if strings.HasPrefix(s, "#") && !strings.Contains(s, "\n") {
		return true
	}
	// Empty strings should go through YAML parsing which converts them to nil.
	// This is the expected behavior for YQ default value expressions.
	if s == "" {
		return false
	}
	// Check for YAML flow syntax (maps or arrays).
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return false
	}
	// Check for multi-line content (could be a YAML document).
	if strings.Contains(s, "\n") {
		return false
	}
	// Single-line strings ending with colons that don't have ": " pattern
	// are likely scalar values (like ARNs) that would be misinterpreted as maps.
	if strings.HasSuffix(s, ":") {
		if !strings.Contains(s, ": ") {
			return true
		}
	}
	return false
}

// isYAMLNullValue checks if a YAML node represents a null value.
func isYAMLNullValue(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && (node.Value == "" || node.Tag == "!!null")
}

// keyMatchesOriginalWithColon checks if the key plus trailing colon(s) matches the original string.
// Only single (:) and double (::) colon suffixes are handled, as real-world values like AWS ARNs
// use at most :: as a separator. Triple or more colons are not matched intentionally.
func keyMatchesOriginalWithColon(key, original string) bool {
	return key+":" == original || key+"::" == original
}

// isMisinterpretedScalar checks if the YAML parser has misinterpreted a scalar string as a map.
// This happens when a string ends with colons (e.g., "value:" or "value::") which YAML
// interprets as a map key with a null value.
func isMisinterpretedScalar(node *yaml.Node, originalResult string) bool {
	// Navigate to document content if this is a document node.
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	// Only check mapping nodes with exactly one key-value pair.
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 {
		return false
	}
	keyNode := node.Content[0]
	valueNode := node.Content[1]
	// Check if this is a misinterpreted scalar: null value and key matches original with colon.
	if !isYAMLNullValue(valueNode) || keyNode.Kind != yaml.ScalarNode {
		return false
	}
	return keyMatchesOriginalWithColon(keyNode.Value, originalResult)
}

// processYAMLNode walks a YAML node tree and adjusts the style of scalar
// string nodes that start with `#` so they round-trip without YAML
// re-interpreting them as comments.
//
// The perf.Track defer is on this entry point only; the recursive worker
// (processYAMLNodeInner) deliberately omits it to avoid inflating the
// metric across every tree node — see processCustomTags /
// processCustomTagsInner for the same pattern.
func processYAMLNode(node *yaml.Node) {
	defer perf.Track(nil, "utils.processYAMLNode")()
	processYAMLNodeInner(node)
}

// processYAMLNodeInner is the recursive worker for processYAMLNode. No
// perf.Track here; the outer call wraps the whole walk with one tracked
// frame.
func processYAMLNodeInner(node *yaml.Node) {
	if node == nil {
		return
	}

	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && strings.HasPrefix(node.Value, "#") {
		node.Style = yaml.SingleQuotedStyle
	}

	for _, child := range node.Content {
		processYAMLNodeInner(child)
	}
}

func EvaluateYqExpressionWithType[T any](atmosConfig *schema.AtmosConfiguration, data T, yq string) (*T, error) {
	defer perf.Track(atmosConfig, "utils.EvaluateYqExpressionWithType")()

	atmosyq.InitExpressionParser()

	evaluator := yqlib.NewStringEvaluator()

	yaml, err := ConvertToYAML(data)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpressionWithType: failed to convert data to YAML: %w", err)
	}

	// UnwrapScalar must stay false: with it enabled yq prints scalar results as bare text, which strips
	// the quotes from strings such as "068007702576". Re-parsing that bare text as YAML then resolves it
	// to a float64 (6.8007702576e+10), losing the leading zero and the original type. With it disabled
	// the YAML encoder keeps type-ambiguous strings quoted, so they round-trip as strings, while
	// integers and floats are printed as plain numbers and keep their types.
	pref := yqlib.YamlPreferences{
		Indent:                      2,
		ColorsEnabled:               false,
		LeadingContentPreProcessing: true,
		PrintDocSeparators:          true,
		UnwrapScalar:                false,
		EvaluateTogether:            false,
	}

	encoder := yqlib.NewYamlEncoder(pref)
	decoder := yqlib.NewYamlDecoder(pref)

	var result string
	atmosyq.WithEvaluationLevel(yqLoggerLevel(atmosConfig), func() {
		result, err = evaluator.Evaluate(yq, yaml, encoder, decoder)
	})
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpressionWithType: failed to evaluate YQ expression '%s': %w", yq, err)
	}

	res, err := UnmarshalYAML[T](result)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpressionWithType: failed to convert YAML to Go type: %w", err)
	}

	return &res, nil
}
