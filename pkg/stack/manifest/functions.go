package manifest

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/tag"
)

// Pure functions operate on manifest data without an engine, filesystem or stack context.
var pureContext = &hcl.EvalContext{Functions: map[string]function.Function{
	"concat":     stdlib.ConcatFunc,
	"contains":   stdlib.ContainsFunc,
	"distinct":   stdlib.DistinctFunc,
	"flatten":    stdlib.FlattenFunc,
	"format":     stdlib.FormatFunc,
	"join":       stdlib.JoinFunc,
	"jsondecode": stdlib.JSONDecodeFunc,
	"jsonencode": stdlib.JSONEncodeFunc,
	"keys":       stdlib.KeysFunc,
	"lower":      stdlib.LowerFunc,
	"max":        stdlib.MaxFunc,
	"merge":      stdlib.MergeFunc,
	"min":        stdlib.MinFunc,
	"sort":       stdlib.SortFunc,
	"split":      stdlib.SplitFunc,
	"trimspace":  stdlib.TrimSpaceFunc,
	"upper":      stdlib.UpperFunc,
	"values":     stdlib.ValuesFunc,
}}

// Keep Atmos calls as tagged YAML nodes until the ordinary stack pipeline consumes
// them. In particular, decoding an import must never fetch state or execute a command.
func decodeExpression(expr hclsyntax.Expression) (any, error) {
	switch v := expr.(type) {
	case *hclsyntax.ParenthesesExpr:
		return decodeExpression(v.Expression)
	case *hclsyntax.FunctionCallExpr:
		if name, ok := strings.CutPrefix(v.Name, "atmos::"); ok {
			return taggedCall(strings.ReplaceAll(name, "::", "."), v)
		}
	case *hclsyntax.TupleConsExpr:
		items := make([]any, len(v.Exprs))
		for i, item := range v.Exprs {
			value, err := decodeExpression(item)
			if err != nil {
				return nil, err
			}
			items[i] = value
		}
		return items, nil
	case *hclsyntax.ObjectConsExpr:
		return decodeObject(v)
	}
	return plainValue(expr)
}

func decodeObject(v *hclsyntax.ObjectConsExpr) (map[string]any, error) {
	items := make(map[string]any, len(v.Items))
	for _, item := range v.Items {
		key, diags := item.KeyExpr.Value(pureContext)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, diags)
		}
		if key.IsNull() {
			return nil, fmt.Errorf("%w: %s: object key cannot be null", errUtils.ErrInvalidStackManifest, item.KeyExpr.Range())
		}
		key, err := convert.Convert(key, cty.String)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, item.KeyExpr.Range(), err)
		}
		value, err := decodeExpression(item.ValueExpr)
		if err != nil {
			return nil, err
		}
		items[key.AsString()] = value
	}
	return items, nil
}

func taggedCall(name string, call *hclsyntax.FunctionCallExpr) (*yaml.Node, error) {
	if !tag.IsValid(name) {
		return nil, fmt.Errorf("%w: %s: unknown Atmos function %s", errUtils.ErrInvalidStackManifest, call.Range(), call.Name)
	}
	if call.ExpandFinal {
		return nil, fmt.Errorf("%w: %s: Atmos functions accept explicit arguments", errUtils.ErrInvalidStackManifest, call.Range())
	}
	nodes := make([]yaml.Node, len(call.Args))
	for i, arg := range call.Args {
		value, err := decodeExpression(arg)
		if err != nil {
			return nil, err
		}
		if err := nodes[i].Encode(value); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, arg.Range(), err)
		}
	}
	return tagArguments(name, call, nodes)
}

func tagArguments(name string, call *hclsyntax.FunctionCallExpr, nodes []yaml.Node) (*yaml.Node, error) {
	if len(nodes) == 1 && acceptsCollection(name, nodes[0].Kind) {
		nodes[0].Tag = tag.ToYAML(name)
		return &nodes[0], nil
	}
	if tag.Scope(name, tag.StackConditionContext).Shapes&tag.Scalar == 0 {
		return nil, fmt.Errorf("%w: %s: %s requires a collection", errUtils.ErrInvalidStackManifest, call.Range(), call.Name)
	}
	args := make([]string, len(nodes))
	for i := range nodes {
		node := &nodes[i]
		if node.Kind != yaml.ScalarNode || tag.IsValidYAML(node.Tag) {
			return nil, fmt.Errorf("%w: %s: %s expects scalar arguments", errUtils.ErrInvalidStackManifest, call.Args[i].Range(), call.Name)
		}
		args[i] = node.Value
		if len(nodes) > 1 {
			args[i] = quoteArgument(node.Value)
		}
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag.ToYAML(name), Value: strings.Join(args, " ")}, nil
}

// A single string carries the full YAML tag payload. For positional arguments,
// preserve token boundaries using the quoting rules of pkg/function/parser.
func quoteArgument(text string) string {
	if text == "" || strings.IndexFunc(text, unicode.IsSpace) >= 0 || strings.ContainsAny(text, "\"'|") {
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	}
	return text
}

func acceptsCollection(name string, kind yaml.Kind) bool {
	shapes := tag.Scope(name, tag.StackContext).Shapes
	return kind == yaml.SequenceNode && shapes&tag.Sequence != 0 || kind == yaml.MappingNode && shapes&tag.Mapping != 0
}
