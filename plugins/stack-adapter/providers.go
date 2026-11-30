package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/hashicorp/terraform-config-inspect/tfconfig"
	"github.com/zclconf/go-cty/cty"
)

// providerFile prepares a module's own provider slots. Require the module to
// declare the same provider source and enforce every Stack version constraint.
func (s *stack) providerFile(project fs.FS, module string, block *hclsyntax.Block, vars cty.Value, bindInput func(string, hcl.Expression) error) ([]byte, error) {
	mapping := block.Body.Attributes["providers"]
	if mapping == nil {
		return nil, nil
	}
	pairs, diags := hcl.ExprMap(mapping.Expr)
	if diags.HasErrors() {
		return nil, diags
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	mod, diagnostics := tfconfig.LoadModuleFromFilesystem(tfconfig.WrapFS(project), module)
	if diagnostics.HasErrors() {
		return nil, fmt.Errorf("%s: cannot inspect module provider requirements: %s", mapping.Range(), diagnostics.Error())
	}
	file := hclwrite.NewEmptyFile()
	seen := map[string]bool{}
	for _, pair := range pairs {
		slot, d := pair.Key.Value(nil)
		if d.HasErrors() || slot.IsNull() || slot.Type() != cty.String {
			return nil, fmt.Errorf("%s: expected a provider slot name", pair.Key.Range())
		}
		name, alias, _ := strings.Cut(slot.AsString(), ".")
		if !hclsyntax.ValidIdentifier(name) || alias != "" && !hclsyntax.ValidIdentifier(alias) || seen[slot.AsString()] {
			return nil, fmt.Errorf("%s: invalid or repeated provider slot", pair.Key.Range())
		}
		seen[slot.AsString()] = true
		traversal, d := hcl.AbsTraversalForExpr(pair.Value)
		if d.HasErrors() || len(traversal) != 3 || traversal.RootName() != "provider" {
			return nil, fmt.Errorf("%s: expected provider.<name>.<alias>", pair.Value.Range())
		}
		typ, ok := traversal[1].(hcl.TraverseAttr)
		instance, valid := traversal[2].(hcl.TraverseAttr)
		declared := s.providers[typ.Name+"."+instance.Name]
		requirement := s.required[typ.Name]
		if !ok || !valid || declared == nil || requirement == nil {
			return nil, fmt.Errorf("%s: unknown provider configuration", pair.Value.Range())
		}
		value, d := requirement.Expr.Value(nil)
		if d.HasErrors() {
			return nil, d
		}
		moduleReq := mod.RequiredProviders[name]
		if moduleReq == nil || value.IsNull() || !value.Type().IsObjectType() {
			return nil, fmt.Errorf("%s: module must declare provider %s", requirement.Range(), name)
		}
		spec := value.AsValueMap()
		src, ok := spec["source"]
		if !ok || src.IsNull() || src.Type() != cty.String || src.AsString() != moduleReq.Source {
			return nil, fmt.Errorf("%s: module and Stack must declare the same source for %s", requirement.Range(), name)
		}
		for field, v := range spec {
			switch field {
			case "source":
			case "version":
				if v.IsNull() || v.Type() != cty.String || !slices.Contains(moduleReq.VersionConstraints, v.AsString()) {
					return nil, fmt.Errorf("%s: module must enforce the Stack version constraint for %s", requirement.Range(), name)
				}
			default:
				return nil, fmt.Errorf("%s: unsupported provider requirement %s", requirement.Range(), field)
			}
		}
		body := file.Body().AppendNewBlock("provider", []string{name}).Body()
		if alias != "" {
			body.SetAttributeValue("alias", cty.StringVal(alias))
		}
		if len(declared.Body.Attributes) > 0 || len(declared.Body.Blocks) > 1 {
			return nil, fmt.Errorf("%s: only a static config block is supported", declared.TypeRange)
		}
		for _, config := range declared.Body.Blocks {
			if config.Type != "config" || len(config.Labels) > 0 || len(config.Body.Blocks) > 0 {
				return nil, fmt.Errorf("%s: expected flat config block", config.TypeRange)
			}
			for _, k := range slices.Sorted(maps.Keys(config.Body.Attributes)) {
				attr := config.Body.Attributes[k]
				expr, err := s.expandLocal(attr.Expr)
				if err != nil {
					return nil, err
				}
				t, _ := hcl.AbsTraversalForExpr(expr)
				_, output := componentRef(t, 3)
				inherited := false
				if len(t) == 2 && t.RootName() == "var" {
					if a, ok := t[1].(hcl.TraverseAttr); ok {
						inherited = s.inheritable[a.Name]
					}
				}
				if output || inherited {
					digest := sha256.Sum256([]byte(slot.AsString() + "." + k))
					input := fmt.Sprintf("atmos_provider_%x", digest[:12])
					if mod.Variables[input] != nil {
						return nil, fmt.Errorf("%s: module already declares generated variable %s", attr.Range(), input)
					}
					if bindInput != nil {
						if err := bindInput(input, expr); err != nil {
							return nil, err
						}
					}
					variable := file.Body().AppendNewBlock("variable", []string{input}).Body()
					variable.SetAttributeValue("sensitive", cty.True)
					body.SetAttributeTraversal(k, hcl.Traversal{hcl.TraverseRoot{Name: "var"}, hcl.TraverseAttr{Name: input}})
					continue
				}
				v, d := expr.Value(&hcl.EvalContext{Variables: map[string]cty.Value{"var": vars}})
				if d.HasErrors() {
					return nil, d
				}
				if !v.IsWhollyKnown() {
					return nil, fmt.Errorf("%s: provider configuration requires bound deployment or import inputs", attr.Range())
				}
				body.SetAttributeValue(k, v)
			}
		}
	}
	return file.Bytes(), nil
}
