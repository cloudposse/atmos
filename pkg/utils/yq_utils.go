// https://github.com/mikefarah/yq
// https://mikefarah.gitbook.io/yq
// https://mikefarah.gitbook.io/yq/recipes
// https://mikefarah.gitbook.io/yq/operators/pipe

package utils

import (
	"fmt"

	"github.com/mikefarah/yq/v4/pkg/yqlib"

	atmosyq "github.com/cloudposse/atmos/internal/yq"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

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

	// Decode with the public decoder: the input shows transported sources as text, so a function
	// tag in the result came from a yamlsource.Unevaluated value and returns as one.
	return atmosyq.Evaluate(atmosConfig, yamlData, yq, atmosyq.Decoding{Unmarshal: UnmarshalYAML[any]})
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
	atmosyq.WithEvaluationLevel(atmosyq.LoggerLevel(atmosConfig), func() {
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
