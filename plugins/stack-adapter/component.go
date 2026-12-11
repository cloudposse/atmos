package main

import (
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

const providerLockFile = ".terraform.lock.hcl"

func (s *stack) instance(project fs.FS, provider, dir, deployment, name string, vars cty.Value) (*pb.DiscoveredComponent, error) {
	b := s.components[name]
	restrictions := slices.Concat(s.restrictions, s.deploymentRestrictions[deployment])
	attrs := b.Body.Attributes
	source := attrs["source"]
	if source == nil {
		return nil, fmt.Errorf("%s: missing module source", b.TypeRange)
	}
	module, d := source.Expr.Value(nil)
	if d.HasErrors() {
		return nil, d
	}
	if module.IsNull() || module.Type() != cty.String {
		return nil, fmt.Errorf("%s: expected module source string", source.Range())
	}
	if !strings.HasPrefix(module.AsString(), "./") && !strings.HasPrefix(module.AsString(), "../") {
		return nil, fmt.Errorf("%s: only project-local module sources are supported", source.Range())
	}
	modulePath := path.Join(dir, module.AsString())
	if !filepath.IsLocal(modulePath) {
		return nil, fmt.Errorf("%s: module escapes project", source.Range())
	}
	module = cty.StringVal("./" + modulePath)
	address := func(component string) *pb.ComponentAddress {
		return &pb.ComponentAddress{Stack: deployment, Component: component, ComponentType: "terraform"}
	}
	unit := &pb.DiscoveredComponent{Provider: provider, Engine: "terraform", Address: address(name), Source: path.Join(dir, ".stack-adapter", provider, deployment, name)}
	deps := map[string]*pb.ComponentDependency{}
	if a := attrs["depends_on"]; a != nil {
		list, d := hcl.ExprList(a.Expr)
		if d.HasErrors() {
			return nil, d
		}
		for _, expr := range list {
			t, d := hcl.AbsTraversalForExpr(expr)
			if d.HasErrors() {
				return nil, d
			}
			target, ok := componentRef(t, 2)
			if !ok {
				return nil, fmt.Errorf("%s: expected component dependency", expr.Range())
			}
			edge := &pb.ComponentDependency{Target: address(target), Kind: pb.ComponentDependency_ORDER}
			deps[target] = edge
			s.origins[edge] = expr.Range()
		}
	}
	inputs := map[string]cty.Value{}
	outputInputs := map[string]cty.Value{}
	bindings := map[string]cty.Value{}
	bindInput := func(input string, expr hcl.Expression) error {
		if _, ok := inputs[input]; ok {
			return fmt.Errorf("%s: repeated module input %s", expr.Range(), input)
		}
		if _, ok := bindings[input]; ok {
			return fmt.Errorf("%s: repeated module input %s", expr.Range(), input)
		}
		if _, ok := outputInputs[input]; ok {
			return fmt.Errorf("%s: repeated module input %s", expr.Range(), input)
		}
		expression, err := s.expandLocal(expr)
		if err != nil {
			return err
		}
		t, _ := hcl.AbsTraversalForExpr(expression)
		if len(t) == 2 && t.RootName() == "var" {
			if attr, ok := t[1].(hcl.TraverseAttr); ok && s.inheritable[attr.Name] {
				binding := map[string]cty.Value{"name": cty.StringVal(attr.Name)}
				if typeAttr := s.variables[attr.Name].Body.Attributes["type"]; typeAttr != nil {
					typ, defaults, diags := typeexpr.TypeConstraintWithDefaults(typeAttr.Expr)
					if diags.HasErrors() {
						return diags
					}
					encoded, err := ctyjson.MarshalType(typ)
					if err != nil {
						return err
					}
					binding["type"] = cty.StringVal(string(encoded))
					if defaults != nil {
						binding["type_constraint"] = cty.StringVal(s.typeConstraints[attr.Name])
					}
				}
				fallback := vars.GetAttr(attr.Name)
				if fallback.IsKnown() {
					binding["default"] = fallback
					origin := s.variables[attr.Name].Body.Attributes["default"].Expr.Range()
					binding["default_origin"] = cty.ObjectVal(map[string]cty.Value{
						"file": cty.StringVal(origin.Filename), "line": cty.NumberIntVal(int64(origin.Start.Line)),
					})
				}
				bindings[input] = cty.ObjectVal(binding)
				return nil
			}
		}
		if target, ok := componentRef(t, 3); ok {
			output, ok := t[2].(hcl.TraverseAttr)
			if !ok {
				return fmt.Errorf("%s: expected output attribute", expr.Range())
			}
			edge := &pb.ComponentDependency{Target: address(target), Kind: pb.ComponentDependency_OUTPUT, HostReadsOutput: true}
			deps[target] = edge
			s.origins[edge] = expression.Range()
			outputInputs[input] = cty.ObjectVal(map[string]cty.Value{"component": cty.StringVal(target), "output": cty.StringVal(output.Name)})
		} else {
			v, d := expression.Value(&hcl.EvalContext{Variables: map[string]cty.Value{"var": vars}})
			if d.HasErrors() {
				return d
			}
			if !v.IsWhollyKnown() {
				if len(restrictions) > 0 {
					return nil
				}
				return fmt.Errorf("%s: expression requires explicit import or deployment inputs", expr.Range())
			}
			inputs[input] = v
		}
		return nil
	}
	if a := attrs["inputs"]; a != nil {
		pairs, d := hcl.ExprMap(a.Expr)
		if d.HasErrors() {
			return nil, d
		}
		for _, pair := range pairs {
			k, d := pair.Key.Value(nil)
			if d.HasErrors() {
				return nil, d
			}
			if k.IsNull() || k.Type() != cty.String {
				return nil, fmt.Errorf("%s: invalid input key", pair.Key.Range())
			}
			if err := bindInput(k.AsString(), pair.Value); err != nil {
				return nil, err
			}
		}
	}
	if len(restrictions) == 0 {
		if _, err := s.providerFile(project, modulePath, b, vars, bindInput); err != nil {
			return nil, err
		}
	}
	for _, target := range slices.Sorted(maps.Keys(deps)) {
		if s.components[target] == nil {
			return nil, fmt.Errorf("%s: unknown component %s", b.TypeRange, target)
		}
		unit.Dependencies = append(unit.Dependencies, deps[target])
	}
	for _, file := range s.files {
		unit.Sources = append(unit.Sources, &pb.ComponentSource{Path: file, Kind: pb.ComponentSource_FILE})
	}
	// Register the optional lock even before it exists so adding or removing it
	// marks every instance that prepares its providers from this root.
	unit.Sources = append(
		unit.Sources,
		&pb.ComponentSource{Kind: pb.ComponentSource_FILE, Path: providerLockPath(dir)},
		&pb.ComponentSource{Kind: pb.ComponentSource_DIRECTORY, Path: modulePath},
	)
	var err error
	fields := map[string]cty.Value{"stack_variable_inputs": cty.ObjectVal(bindings), "hcl_root": cty.StringVal(dir), "hcl_digest": cty.StringVal(s.digest), "hcl_deployment": cty.StringVal(deployment)}
	if len(restrictions) > 0 {
		fields["execution_restriction"] = cty.StringVal(strings.Join(restrictions, "; "))
	}
	files := make([]cty.Value, 0, len(s.files))
	for _, file := range s.files {
		files = append(files, cty.StringVal(file))
	}
	fields["source_files"] = cty.TupleVal(files)
	configuration := cty.ObjectVal(fields)
	workdir := cty.ObjectVal(map[string]cty.Value{"enabled": cty.True})
	unit.Configuration, err = component.Encode(cty.ObjectVal(map[string]cty.Value{
		"source":                  module,
		"vars":                    cty.ObjectVal(inputs),
		"component_output_inputs": cty.ObjectVal(outputInputs),
		"settings":                cty.ObjectVal(map[string]cty.Value{"configuration": configuration}),
		"provision":               cty.ObjectVal(map[string]cty.Value{"workdir": workdir}),
	}))
	return unit, err
}

func componentRef(t hcl.Traversal, length int) (string, bool) {
	if len(t) != length || t.RootName() != "component" {
		return "", false
	}
	target, ok := t[1].(hcl.TraverseAttr)
	return target.Name, ok
}
