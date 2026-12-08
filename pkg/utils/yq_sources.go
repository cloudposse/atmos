package utils

import (
	"fmt"
	"strings"

	yaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// EvaluateYqExpressionWithSources applies yq to configuration that a describe command prints,
// keeping each unevaluated YAML function an explicit tag.
//
// EvaluateYqExpression shows a function as its plain "!tag argument" string, which in output
// cannot be told apart from an authored quoted string with the same text. Here yq reads the
// tags exactly as the output shows them without a query, and each tag in the result becomes a
// function source again. The result is then printed like an unqueried section: YAML output
// restores the tags, and JSON output shows the "!tag argument" expressions.
func EvaluateYqExpressionWithSources(atmosConfig *schema.AtmosConfiguration, data any, yq string) (any, error) {
	defer perf.Track(atmosConfig, "utils.EvaluateYqExpressionWithSources")()

	// A source inside larger text cannot be restored as a tag, so it is shown as its expression.
	yamlData, err := ConvertToYAML(yamlsource.DisplayEmbedded(data))
	if err != nil {
		return nil, fmt.Errorf("EvaluateYqExpression: failed to convert data to YAML: %w", err)
	}
	return evaluateYqData(atmosConfig, yamlData, yq, true)
}

// tagsToSources replaces each node with an explicit YAML function tag by its function source,
// the reverse of yamlsource.RestoreTags. A tag on a scalar or a sequence is a function
// argument; a tag on a mapping cannot come from a source and is reported.
func tagsToSources(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	if isFunctionTag(node.Tag) {
		value, err := sourceOf(node)
		if err != nil {
			return err
		}
		*node = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Line: node.Line, Column: node.Column}
		return nil
	}
	for _, child := range node.Content {
		if err := tagsToSources(child); err != nil {
			return err
		}
	}
	return nil
}

// isFunctionTag reports whether tag is an explicit local tag such as !env, not a YAML core tag.
func isFunctionTag(tag string) bool {
	return strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!")
}

// sourceOf encodes a tagged node as a function source. A sequence argument is kept as a flow
// sequence, which yamlsource.RestoreTags turns back into a tagged sequence.
func sourceOf(node *yaml.Node) (string, error) {
	switch node.Kind {
	case yaml.ScalarNode:
		return yamlsource.Source{Tag: node.Tag, Argument: node.Value}.Encode(), nil
	case yaml.SequenceNode:
		sequence := *node
		sequence.Tag, sequence.Style = "!!seq", yaml.FlowStyle
		encoded, err := yaml.Marshal(&sequence)
		if err != nil {
			return "", fmt.Errorf("%w: '%s': %w", errUtils.ErrUnsupportedYamlTag, node.Tag, err)
		}
		argument := strings.TrimSpace(string(encoded))
		return yamlsource.Source{Tag: node.Tag, Argument: argument, Sequence: true}.Encode(), nil
	default:
		return "", fmt.Errorf("%w: '%s' on a mapping in the query result", errUtils.ErrUnsupportedYamlTag, node.Tag)
	}
}
