package yq

import (
	"fmt"
	"strings"

	"github.com/mikefarah/yq/v4/pkg/yqlib"
	logging "gopkg.in/op/go-logging.v1"
	yaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// logLevelTrace is the Atmos log level that turns on yq's own diagnostics.
const logLevelTrace = "Trace"

// Decoding describes how Evaluate turns a yq result into Go values.
type Decoding struct {
	// Prepare, when set, rewrites the parsed result before it is decoded, for example to turn
	// explicit YAML function tags back into function sources.
	Prepare func(node *yaml.Node) error
	// Unmarshal decodes the YAML text of the result into Go values.
	Unmarshal func(text string) (any, error)
	// ResultsAsList returns an expression's several results (for example from `.[].name` or
	// the comma operator) as one list holding them in order. Without it, the results are
	// printed one after another and read back as one value, which keeps the established
	// behavior of YAML functions that run queries (for example `!include`): plain scalars
	// fold into one string ("a b") and mappings merge into one mapping.
	ResultsAsList bool
}

// LoggerLevel computes the yq logger level for the given Atmos
// configuration, without applying it. Non-Trace log levels silence yq's
// internal diagnostics; Trace restores yq's default verbosity (Debug) so
// users asking for everything see everything, forwarded through the Atmos
// logger. Callers apply the result via WithEvaluationLevel so the
// level stays fixed for the whole evaluation it governs, rather than
// setting it as a standalone side effect a concurrent caller could change
// mid-evaluation.
func LoggerLevel(atmosConfig *schema.AtmosConfiguration) logging.Level {
	defer perf.Track(atmosConfig, "yq.LoggerLevel")()

	if atmosConfig != nil && atmosConfig.Logs.Level == logLevelTrace {
		return logging.DEBUG
	}
	return SilentLevel
}

// Evaluate runs yq over yamlData and decodes the result as Go values, as decoding describes.
// A scalar result that YAML would misread, such as an ARN that ends with colons, is returned as
// its text, and an empty-string result as nil.
func Evaluate(atmosConfig *schema.AtmosConfiguration, yamlData string, yq string, decoding Decoding) (any, error) {
	defer perf.Track(atmosConfig, "yq.Evaluate")()

	result, err := evaluateToYAML(atmosConfig, yamlData, yq, decoding.ResultsAsList)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: %w", err)
	}

	trimmedResult := strings.TrimSpace(result)

	// Handle scalar strings that could be misinterpreted by the YAML parser.
	// When yq returns an unquoted scalar, special characters like trailing
	// colons can cause the YAML parser to misinterpret the value as a map.
	// E.g., "arn:aws:secretsmanager:...::password::" would become {"password:": null}.
	if IsScalarString(trimmedResult) {
		return trimmedResult, nil
	}

	var node yaml.Node
	err = yaml.Unmarshal([]byte(result), &node)
	if err != nil {
		if !strings.Contains(trimmedResult, "\n") {
			return trimmedResult, nil
		}
		return nil, fmt.Errorf("EvaluateYqExpression: %w: failed to unmarshal result: %w", errUtils.ErrYqEvaluation, err)
	}

	// Check if the YAML parser misinterpreted a scalar string as a map.
	// This happens when the string contains colons that look like YAML map syntax.
	if IsMisinterpretedScalar(&node, trimmedResult) {
		return trimmedResult, nil
	}

	return decodeNode(&node, trimmedResult, decoding)
}

// decodeNode decodes a parsed yq result as Go values. The result text, trimmedResult, is
// returned as is when it cannot be decoded as one value.
func decodeNode(node *yaml.Node, trimmedResult string, decoding Decoding) (any, error) {
	if decoding.Prepare != nil {
		if err := decoding.Prepare(node); err != nil {
			return nil, fmt.Errorf("EvaluateYqExpression: %w", err)
		}
	}

	ProcessYAMLNode(node)
	resultBytes, err := yaml.Marshal(node)
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: %w: failed to marshal processed node: %w", errUtils.ErrYqEvaluation, err)
	}

	res, err := decoding.Unmarshal(string(resultBytes))
	if err != nil {
		if !strings.Contains(trimmedResult, "\n") {
			return trimmedResult, nil
		}
		return nil, fmt.Errorf("EvaluateYqExpression: %w: failed to convert YAML to Go type: %w", errUtils.ErrYqEvaluation, err)
	}

	// An empty-string scalar result is reported as nil, matching the documented behavior of YQ default
	// value expressions such as `.key // ""`.
	if str, ok := res.(string); ok && str == "" {
		return nil, nil
	}

	return res, nil
}

// EvaluateToYAML runs the yq expression over yamlText and returns the
// resulting YAML text as yq printed it, without decoding it into Go values.
// Callers that splice the result straight back into a YAML node tree (the
// tag-preserving !include path) rely on this: a custom tag in the input, such
// as a CloudFormation `!Ref`, survives the round trip, which a decode to `any`
// would silently drop.
func EvaluateToYAML(atmosConfig *schema.AtmosConfiguration, yamlText string, yq string) (string, error) {
	defer perf.Track(atmosConfig, "yq.EvaluateToYAML")()

	return evaluateToYAML(atmosConfig, yamlText, yq, false)
}

// evaluateToYAML runs the yq expression over yamlText and returns the YAML text of the result.
// With resultsAsList, several results are printed as one YAML sequence (see evaluateResults);
// otherwise they are printed one after another, exactly as yq prints them.
func evaluateToYAML(atmosConfig *schema.AtmosConfiguration, yamlText string, yq string, resultsAsList bool) (string, error) {
	InitExpressionParser()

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
	WithEvaluationLevel(LoggerLevel(atmosConfig), func() {
		if !resultsAsList {
			result, err = yqlib.NewStringEvaluator().Evaluate(yq, yamlText, encoder, decoder)
			return
		}
		var expression *yqlib.ExpressionNode
		expression, err = yqlib.ExpressionParser.ParseExpression(yq)
		if err != nil {
			return
		}
		result, err = evaluateResults(expression, yamlText, encoder, decoder)
	})
	if err != nil {
		return "", fmt.Errorf("%w: failed to evaluate YQ expression '%s': %w", errUtils.ErrYqEvaluation, yq, err)
	}
	return result, nil
}
