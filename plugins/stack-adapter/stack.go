package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

type stack struct {
	origins                dependencyOrigins
	engine                 string
	typeConstraints        map[string]string
	deploymentRestrictions map[string][]string
	digest                 string
	required               map[string]*hclsyntax.Attribute
	providers              map[string]*hclsyntax.Block
	inheritable            map[string]bool
	locals                 map[string]*hclsyntax.Attribute
	restrictions           []string
	components             map[string]*hclsyntax.Block
	deployments            map[string]*hclsyntax.Block
	variables              map[string]*hclsyntax.Block
	files                  []string
}

func loadStack(project fs.FS, dir string, catalog bool) (*stack, error) {
	s := &stack{
		typeConstraints:        map[string]string{},
		deploymentRestrictions: map[string][]string{},
		required:               map[string]*hclsyntax.Attribute{},
		providers:              map[string]*hclsyntax.Block{},
		locals:                 map[string]*hclsyntax.Attribute{},
		components:             map[string]*hclsyntax.Block{},
		deployments:            map[string]*hclsyntax.Block{},
		variables:              map[string]*hclsyntax.Block{},
	}
	digest := sha256.New()
	entries, err := fs.ReadDir(project, dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		deployment := strings.HasSuffix(entry.Name(), ".tfdeploy.hcl")
		if deployment && catalog || !deployment && !strings.HasSuffix(entry.Name(), ".tfcomponent.hcl") {
			continue
		}
		name := path.Join(dir, entry.Name())
		src, err := fs.ReadFile(project, name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(digest, "%d:%s%d:", len(name), name, len(src))
		digest.Write(src)
		file, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, diags
		}
		body := file.Body.(*hclsyntax.Body)
		if len(body.Attributes) > 0 {
			return nil, fmt.Errorf("%s: unexpected top-level attributes", name)
		}
		s.files = append(s.files, name)
		for _, b := range body.Blocks {
			var blocks map[string]*hclsyntax.Block
			var allowed []string
			switch {
			case !deployment && b.Type == "required_providers":
				if len(b.Labels) != 0 || len(b.Body.Blocks) > 0 {
					return nil, fmt.Errorf("%s: invalid required_providers block", b.TypeRange)
				}
				for k, a := range b.Body.Attributes {
					if s.required[k] != nil {
						return nil, fmt.Errorf("%s: duplicate provider requirement", a.NameRange)
					}
					s.required[k] = a
				}
				continue
			case !deployment && b.Type == "provider":
				if len(b.Labels) != 2 {
					return nil, fmt.Errorf("%s: expected provider name and alias", b.TypeRange)
				}
				key := strings.Join(b.Labels, ".")
				if s.providers[key] != nil {
					return nil, fmt.Errorf("%s: duplicate provider %s", b.TypeRange, key)
				}
				s.providers[key] = b
				continue
			case !deployment && b.Type == "locals":
				if len(b.Labels) > 0 || len(b.Body.Blocks) > 0 {
					return nil, fmt.Errorf("%s: invalid locals block", b.TypeRange)
				}
				for k, a := range b.Body.Attributes {
					if s.locals[k] != nil {
						return nil, fmt.Errorf("%s: duplicate local %s", a.NameRange, k)
					}
					s.locals[k] = a
				}
				continue
			case deployment && slices.Contains([]string{"deployment_group", "deployment_auto_approve", "identity_token", "store", "publish_output", "upstream_input"}, b.Type):
				s.restrictions = append(s.restrictions, fmt.Sprintf("%s: %s requires HCP Terraform", b.TypeRange, b.Type))
				continue
			case !deployment && b.Type == "output":
				// Deployment-wide outputs belong to the Stacks runtime. Component outputs remain available independently.
				s.restrictions = append(s.restrictions, fmt.Sprintf("%s: deployment-level output requires HCP Terraform", b.TypeRange))
				continue
			case deployment && b.Type == "deployment":
				blocks = s.deployments
				allowed = []string{"inputs", "deployment_group", "destroy", "import"}
			case !deployment && b.Type == "component":
				blocks = s.components
				allowed = []string{"source", "inputs", "providers", "depends_on"}
			case !deployment && b.Type == "variable":
				blocks = s.variables
				allowed = []string{"type", "default", "description"}
			default:
				return nil, fmt.Errorf("%s: unsupported %s block", b.TypeRange, b.Type)
			}
			if len(b.Labels) != 1 || !hclsyntax.ValidIdentifier(b.Labels[0]) {
				return nil, fmt.Errorf("%s: expected one identifier", b.TypeRange)
			}
			if old := blocks[b.Labels[0]]; old != nil {
				return nil, fmt.Errorf("%s: duplicate %s %q previously defined at %s", b.TypeRange, b.Type, b.Labels[0], old.TypeRange)
			}
			if len(b.Body.Blocks) > 0 {
				return nil, fmt.Errorf("%s: unsupported nested block", b.Body.Blocks[0].TypeRange)
			}
			for key, a := range b.Body.Attributes {
				if !slices.Contains(allowed, key) {
					return nil, fmt.Errorf("%s: unsupported %s attribute %q", a.NameRange, b.Type, key)
				}
			}
			if b.Type == "deployment" {
				for _, attr := range []string{"deployment_group", "destroy", "import"} {
					if a := b.Body.Attributes[attr]; a != nil {
						s.deploymentRestrictions[b.Labels[0]] = append(s.deploymentRestrictions[b.Labels[0]], fmt.Sprintf("%s: %s requires HCP Terraform", a.NameRange, attr))
					}
				}
			}
			if b.Type == "variable" {
				if a := b.Body.Attributes["type"]; a != nil {
					s.typeConstraints[b.Labels[0]] = string(a.Expr.Range().SliceBytes(src))
				}
			}
			blocks[b.Labels[0]] = b
		}
	}
	s.digest = hex.EncodeToString(digest.Sum(nil))
	return s, nil
}

func (s *stack) bind(deployment string, overrides map[string]cty.Value) (cty.Value, error) {
	vars := map[string]cty.Value{}
	if b := s.deployments[deployment]; b != nil {
		if a := b.Body.Attributes["inputs"]; a != nil {
			var ctx *hcl.EvalContext
			if len(s.restrictions) > 0 || len(s.deploymentRestrictions[deployment]) > 0 {
				ctx = &hcl.EvalContext{Variables: map[string]cty.Value{"identity_token": cty.DynamicVal, "store": cty.DynamicVal, "upstream_input": cty.DynamicVal}}
			}
			v, d := a.Expr.Value(ctx)
			if d.HasErrors() {
				return cty.NilVal, d
			}
			if v.IsNull() || !v.Type().IsObjectType() {
				return cty.NilVal, fmt.Errorf("%s: expected input object", a.Range())
			}
			vars = v.AsValueMap()
			if vars == nil {
				vars = map[string]cty.Value{}
			}
		}
	}
	maps.Copy(vars, overrides)
	s.inheritable = map[string]bool{}

	for k := range vars {
		if s.variables[k] == nil {
			return cty.NilVal, fmt.Errorf("deployment %s supplies undeclared variable %s", deployment, k)
		}
	}
	for k, b := range s.variables {
		if _, ok := vars[k]; ok {
			continue
		}
		s.inheritable[k] = true
		a := b.Body.Attributes["default"]
		if a == nil {
			vars[k] = cty.DynamicVal
			continue
		}
		v, d := a.Expr.Value(nil)
		if d.HasErrors() {
			return cty.NilVal, d
		}
		vars[k] = v
	}
	for k, b := range s.variables {
		if a := b.Body.Attributes["type"]; a != nil {
			typ, defaults, d := typeexpr.TypeConstraintWithDefaults(a.Expr)
			if d.HasErrors() {
				return cty.NilVal, d
			}
			value := vars[k]
			if defaults != nil {
				value = defaults.Apply(value)
			}
			converted, err := convert.Convert(value, typ)
			if err != nil {
				return cty.NilVal, fmt.Errorf("%s: invalid value for %s: %w", a.Range(), k, err)
			}
			vars[k] = converted
		}
	}
	return cty.ObjectVal(vars), nil
}

// Follow local aliases without reading component state, including aliases to component outputs.
func (s *stack) expandLocal(expr hcl.Expression) (hcl.Expression, error) {
	seen := map[string]bool{}
	for {
		t, _ := hcl.AbsTraversalForExpr(expr)
		if len(t) != 2 || t.RootName() != "local" {
			return expr, nil
		}
		attr, ok := t[1].(hcl.TraverseAttr)
		if !ok {
			return expr, nil
		}
		local := s.locals[attr.Name]
		if local == nil {
			return nil, fmt.Errorf("%s: unknown local %s", expr.Range(), attr.Name)
		}
		if seen[attr.Name] {
			return nil, fmt.Errorf("%s: local dependency cycle at %s", expr.Range(), attr.Name)
		}
		seen[attr.Name] = true
		expr = local.Expr
	}
}
