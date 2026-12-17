package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/tag"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

const yamlStringTag = "!!str"

// Convert translates source declarations without resolving imports or deferred functions.
func Convert(path string, src []byte, to string) ([]byte, error) {
	defer perf.Track(nil, "manifest.Convert")()
	switch {
	case IsHCL(path) && to == "yaml":
		docs, err := DecodeHCL(path, string(src))
		if err != nil {
			return nil, err
		}
		var out bytes.Buffer
		enc := yaml.NewEncoder(&out)
		enc.SetIndent(2)
		for _, doc := range docs {
			if err := enc.Encode(doc.Config); err != nil {
				return nil, err
			}
		}
		return out.Bytes(), enc.Close()
	case (filepath.Ext(path) == ".yaml" || filepath.Ext(path) == ".yml") && to == "hcl":
		return yamlToHCL(path, src)
	default:
		return nil, fmt.Errorf("%w: expected .yaml/.yml to hcl or .atmos.hcl to yaml", errUtils.ErrInvalidStackManifest)
	}
}

func yamlToHCL(path string, src []byte) ([]byte, error) {
	file := hclwrite.NewEmptyFile()
	dec := yaml.NewDecoder(bytes.NewReader(src))
	for count := 0; ; count++ {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) && count > 0 {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, path, err)
		}
		// Match the stack loader before yaml.v3 can coerce digit strings to lossy floats.
		scalar.PreserveDigitStrings(&doc)
		if err := appendManifestBlock(file, doc.Content[0]); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	result := file.Bytes()
	// Validate names across documents and function argument shapes with the native decoder.
	_, err := DecodeHCL(path+HCLExtension, string(result))
	return result, err
}

func appendManifestBlock(file *hclwrite.File, root *yaml.Node) error {
	if root.Kind != yaml.MappingNode || root.ShortTag() != "!!map" {
		return nodeError(root, "expected a manifest mapping")
	}
	body := file.Body().AppendNewBlock("stack", nil).Body()
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != yamlStringTag || !hclsyntax.ValidIdentifier(key.Value) {
			return nodeError(key, "expected an HCL attribute name")
		}
		if body.GetAttribute(key.Value) != nil {
			return nodeError(key, "duplicate manifest key")
		}
		tokens, err := expressionTokens(value)
		if err != nil {
			return err
		}
		body.SetAttributeRaw(key.Value, tokens)
	}
	return nil
}

func nodeError(n *yaml.Node, message string) error {
	return fmt.Errorf("%w at line %d, column %d: %s (%s)", errUtils.ErrInvalidStackManifest, n.Line, n.Column, message, n.ShortTag())
}

func expressionTokens(n *yaml.Node) (hclwrite.Tokens, error) {
	if n.Kind == yaml.AliasNode {
		return nil, nodeError(n, "expand YAML aliases before conversion")
	}
	if tag.IsValidYAML(n.Tag) {
		return functionTokens(n)
	}
	switch n.ShortTag() {
	case "!!map":
		return mappingTokens(n)
	case "!!seq":
		return sequenceTokens(n)
	case yamlStringTag:
		return hclwrite.TokensForValue(cty.StringVal(n.Value)), nil
	case "!!null":
		return hclwrite.TokensForIdentifier("null"), nil
	case "!!bool", "!!int", "!!float":
		return numericOrBoolTokens(n)
	default:
		return nil, nodeError(n, "unsupported YAML value")
	}
}

func mappingTokens(n *yaml.Node) (hclwrite.Tokens, error) {
	attrs := make([]hclwrite.ObjectAttrTokens, 0, len(n.Content)/2)
	seen := map[string]*yaml.Node{}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != yamlStringTag {
			return nil, nodeError(key, "expected a unique string key")
		}
		// cty normalizes object keys to NFC when emitting HCL.
		normalized := cty.NormalizeString(key.Value)
		if first := seen[normalized]; first != nil {
			return nil, nodeError(key, fmt.Sprintf("duplicate HCL key %q after normalization (first declared at line %d, column %d)", normalized, first.Line, first.Column))
		}
		seen[normalized] = key
		value, err := expressionTokens(n.Content[i+1])
		if err != nil {
			return nil, err
		}
		attrs = append(attrs, hclwrite.ObjectAttrTokens{Name: hclwrite.TokensForValue(cty.StringVal(key.Value)), Value: value})
	}
	return hclwrite.TokensForObject(attrs), nil
}

func sequenceTokens(n *yaml.Node) (hclwrite.Tokens, error) {
	var elems []hclwrite.Tokens
	for _, child := range n.Content {
		value, err := expressionTokens(child)
		if err != nil {
			return nil, err
		}
		elems = append(elems, value)
	}
	return hclwrite.TokensForTuple(elems), nil
}

func functionTokens(n *yaml.Node) (hclwrite.Tokens, error) {
	arg := *n
	arg.Tag = ""
	if arg.Kind == yaml.ScalarNode {
		arg.Tag = yamlStringTag
	}
	value, err := expressionTokens(&arg)
	if err != nil {
		return nil, err
	}
	name := "atmos::" + strings.ReplaceAll(tag.FromYAML(n.Tag), ".", "::")
	return hclwrite.TokensForFunctionCall(name, value), nil
}

func numericOrBoolTokens(n *yaml.Node) (hclwrite.Tokens, error) {
	var value any
	if err := n.Decode(&value); err != nil {
		return nil, fmt.Errorf("%w at line %d, column %d: %w", errUtils.ErrInvalidStackManifest, n.Line, n.Column, err)
	}
	if b, ok := value.(bool); ok {
		return hclwrite.TokensForValue(cty.BoolVal(b)), nil
	}
	num, err := cty.ParseNumberVal(fmt.Sprint(value))
	if err != nil || num.RawEquals(cty.PositiveInfinity) || num.RawEquals(cty.NegativeInfinity) {
		return nil, nodeError(n, "expected a finite number")
	}
	return hclwrite.TokensForValue(num), nil
}
