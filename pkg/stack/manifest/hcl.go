// Package manifest decodes native Atmos stack declarations.
package manifest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const nameKey = "name"

// HCLExtension identifies a native Atmos HCL stack manifest.
const HCLExtension = ".atmos.hcl"

// IsHCL recognizes native stack manifests within configured stack paths.
// Other HCL dialects belong to the component implementation or its plugins.
func IsHCL(path string) bool {
	defer perf.Track(nil, "manifest.IsHCL")()
	return strings.HasSuffix(path, HCLExtension)
}

// FilterStackPaths skips HCL files owned by other tools in discovery and import globs.
// Glob results may be cached and shared with other callers.
func FilterStackPaths(paths []string) []string {
	defer perf.Track(nil, "manifest.FilterStackPaths")()
	foreign := func(path string) bool {
		return (strings.HasSuffix(path, ".hcl") || strings.HasSuffix(path, ".star")) && !IsNative(path)
	}
	if !slices.ContainsFunc(paths, foreign) {
		return paths
	}
	return slices.DeleteFunc(slices.Clone(paths), foreign)
}

// Document is one logical stack or an imported catalog in a physical manifest.
type Document struct {
	Name      string
	Config    map[string]any
	Positions u.PositionMap
}

// DecodeHCL reads native stack declarations without executing Atmos functions.
func DecodeHCL(path, source string) ([]Document, error) {
	defer perf.Track(nil, "manifest.DecodeHCL")()
	file, diags := hclsyntax.ParseConfig([]byte(source), path, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, diags)
	}
	body := file.Body.(*hclsyntax.Body)
	if diags := hclsyntax.VisitAll(body, checkObjectKeys); diags.HasErrors() {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, diags)
	}
	return decodeStackDocuments(body)
}

// Inspect each object before HCL evaluates it, including literals nested in
// function calls. Merging two different objects may still override a key.
func checkObjectKeys(node hclsyntax.Node) hcl.Diagnostics {
	object, ok := node.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil
	}
	seen := make(map[string]struct{}, len(object.Items))
	for _, item := range object.Items {
		key, diags := item.KeyExpr.Value(pureContext)
		if diags.HasErrors() || key.IsNull() || !key.IsKnown() {
			// Leave invalid keys and expressions needing a loop variable to HCL.
			continue
		}
		key, err := convert.Convert(key, cty.String)
		if err != nil {
			continue
		}
		name := key.AsString()
		if _, exists := seen[name]; exists {
			return hcl.Diagnostics{&hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("duplicate HCL object key %q", name),
				Subject:  item.KeyExpr.Range().Ptr(),
			}}
		}
		seen[name] = struct{}{}
	}
	return nil
}

func decodeStackDocuments(body *hclsyntax.Body) ([]Document, error) {
	var docs []Document
	seen := map[string]hcl.Range{}
	for _, block := range body.Blocks {
		if block.Type != "stack" {
			continue
		}
		doc, err := decodeStackBlock(block)
		if err != nil {
			return nil, err
		}
		if other, ok := seen[doc.Name]; ok {
			return nil, fmt.Errorf("%w: %s: duplicate stack %q first declared at %s", errUtils.ErrInvalidStackManifest, block.TypeRange, doc.Name, other)
		}
		seen[doc.Name] = block.TypeRange
		docs = append(docs, doc)
	}
	if len(docs) == 0 {
		doc, err := decodeDocument(body)
		return []Document{doc}, err
	}
	if len(docs) != len(body.Blocks) || len(body.Attributes) != 0 {
		return nil, fmt.Errorf("%w: %s: put manifest sections inside their stack blocks", errUtils.ErrInvalidStackManifest, body.SrcRange)
	}
	if _, ok := seen[""]; ok && len(docs) > 1 {
		return nil, fmt.Errorf("%w: %s: each stack in a multi-stack file needs a name", errUtils.ErrInvalidStackManifest, seen[""])
	}
	return docs, nil
}

func position(r hcl.Range) u.Position { return u.Position{Line: r.Start.Line, Column: r.Start.Column} }

func decodeDocument(body *hclsyntax.Body) (Document, error) {
	doc := Document{Positions: u.PositionMap{}}
	m, err := decodeBody(body, "", doc.Positions, false)
	if err != nil {
		return Document{}, err
	}
	doc.Config = m
	doc.Name, _ = m[nameKey].(string)
	return doc, nil
}

func decodeBody(body *hclsyntax.Body, parent string, positions u.PositionMap, componentGroup bool) (map[string]any, error) {
	result := make(map[string]any)
	for key, attr := range body.Attributes {
		value, err := decodeExpression(attr.Expr)
		if err != nil {
			return nil, err
		}
		result[key] = value
		recordValuePositions(positions, u.AppendJSONPathKey(parent, key), attr.Expr)
	}
	for _, block := range body.Blocks {
		key := block.Type
		if componentGroup && block.Type == "component" && len(block.Labels) == 1 {
			key = block.Labels[0]
		} else if len(block.Labels) != 0 {
			return nil, fmt.Errorf("%w: %s: unexpected labels on %s block", errUtils.ErrInvalidStackManifest, block.TypeRange, block.Type)
		}
		if _, ok := result[key]; ok {
			return nil, fmt.Errorf("%w: %s: duplicate manifest key %q", errUtils.ErrInvalidStackManifest, block.TypeRange, key)
		}
		child := u.AppendJSONPathKey(parent, key)
		positions[child] = position(block.TypeRange)
		value, err := decodeBody(block.Body, child, positions, parent == "components")
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, nil
}

// Record nested literal locations for schema diagnostics and import provenance.
func recordValuePositions(positions u.PositionMap, path string, expr hclsyntax.Expression) {
	positions[path] = position(expr.Range())
	switch value := expr.(type) {
	case *hclsyntax.TupleConsExpr:
		for i, item := range value.Exprs {
			recordValuePositions(positions, u.AppendJSONPathIndex(path, i), item)
		}
	case *hclsyntax.ObjectConsExpr:
		for _, item := range value.Items {
			key, diags := item.KeyExpr.Value(pureContext)
			if !diags.HasErrors() && key.Type() == cty.String && !key.IsNull() {
				recordValuePositions(positions, u.AppendJSONPathKey(path, key.AsString()), item.ValueExpr)
			}
		}
	}
}

func decodeStackBlock(block *hclsyntax.Block) (Document, error) {
	if len(block.Labels) > 1 {
		return Document{}, fmt.Errorf("%w: %s: stack accepts at most one name", errUtils.ErrInvalidStackManifest, block.TypeRange)
	}
	doc, err := decodeDocument(block.Body)
	if err != nil {
		return Document{}, err
	}
	if len(block.Labels) == 1 {
		doc.Name = block.Labels[0]
		if _, ok := doc.Config[nameKey]; ok {
			return Document{}, fmt.Errorf("%w: %s: specify the stack name once", errUtils.ErrInvalidStackManifest, block.TypeRange)
		}
		doc.Config[nameKey] = doc.Name
		doc.Positions[nameKey] = position(block.LabelRanges[0])
	}
	return doc, nil
}

func plainValue(expr hclsyntax.Expression) (any, error) {
	v, diags := expr.Value(pureContext)
	if diags.HasErrors() {
		for _, diag := range diags {
			call, ok := hcl.DiagnosticExtra[hclsyntax.FunctionCallUnknownDiagExtra](diag)
			if ok && strings.HasPrefix(call.CalledFunctionNamespace(), "atmos::") {
				diag.Detail += " Use an Atmos call as the entire value of a field or list element so it can be resolved during stack processing."
			}
		}
		return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, diags)
	}
	data, err := ctyjson.Marshal(v, v.Type())
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, expr.Range(), err)
	}
	var value any
	if err := yaml.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrInvalidStackManifest, expr.Range(), err)
	}
	return value, nil
}
