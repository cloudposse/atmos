package yaml

import (
	"fmt"

	goyaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosyq "github.com/cloudposse/atmos/internal/yq"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// EvaluateYqExpressionWithSources applies yq to configuration that a describe command prints,
// keeping each unevaluated YAML function an explicit tag.
//
// EvaluateYqExpression in pkg/utils shows a function as its plain "!tag argument" string,
// which in output cannot be told apart from an authored quoted string with the same text. Here
// yq reads the tags exactly as the output shows them without a query, and each tag in the result
// becomes a function source again. The result is then printed like an unqueried section: YAML
// output restores the tags, and JSON output shows the "!tag argument" expressions.
func EvaluateYqExpressionWithSources(atmosConfig *schema.AtmosConfiguration, data any, yq string) (any, error) {
	defer perf.Track(atmosConfig, "yaml.EvaluateYqExpressionWithSources")()

	// A source inside larger text cannot be restored as a tag, so it is shown as its expression.
	yamlData, err := u.ConvertToYAML(yamlsource.DisplayEmbedded(data))
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: failed to convert data to YAML: %w", err)
	}
	// The result holds function sources, which the public decoder would turn into Unevaluated
	// values, so the internal decoder keeps them and output restores each tag.
	// Several results (for example from `.[].component`) are returned as a list, so they are
	// not folded into one string or merged into one mapping.
	return atmosyq.Evaluate(atmosConfig, yamlData, yq, atmosyq.Decoding{Prepare: tagsToSources, Unmarshal: UnmarshalWithSources[any], ResultsAsList: true})
}

// tagsToSources turns the explicit YAML function tags in a yq result back into function sources.
// A function tag on a mapping cannot come from a source and is reported.
func tagsToSources(node *goyaml.Node) error {
	if tag, ok := yamlsource.CaptureTags(node); !ok {
		return fmt.Errorf("%w: '%s' on a mapping in the query result", errUtils.ErrUnsupportedYamlTag, tag)
	}
	return nil
}
