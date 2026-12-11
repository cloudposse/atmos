package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/apparentlymart/go-versions/versions"
	"github.com/apparentlymart/go-versions/versions/constraints"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/hashicorp/terraform-config-inspect/tfconfig"
	registry "github.com/hashicorp/terraform-registry-address"
	"github.com/zclconf/go-cty/cty"
)

const providerSlotSeparator = "."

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
		slot, err := providerSlot(pair.Key)
		if err != nil {
			return nil, err
		}
		name, alias, _ := strings.Cut(slot, providerSlotSeparator)
		if mod.ProviderConfigs[slot] != nil {
			return nil, fmt.Errorf("%s: %w: module already configures %s", pair.Key.Range(), errInvalidProviderSlot, slot)
		}
		if seen[slot] {
			return nil, fmt.Errorf("%s: %w: repeated %s", pair.Key.Range(), errInvalidProviderSlot, slot)
		}
		seen[slot] = true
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
		if !ok || src.IsNull() || src.Type() != cty.String || !sameProvider(src.AsString(), moduleReq.Source, s.engine) {
			return nil, fmt.Errorf("%s: module and Stack must declare the same source for %s", requirement.Range(), name)
		}
		for field, v := range spec {
			switch field {
			case "source":
			case "version":
				if v.IsNull() || v.Type() != cty.String || !enforcesVersion(moduleReq.VersionConstraints, v.AsString()) {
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
					digest := sha256.Sum256([]byte(slot + "." + k))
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

func providerSlot(key hcl.Expression) (string, error) {
	traversal, diags := hcl.AbsTraversalForExpr(key)
	if !diags.HasErrors() {
		switch len(traversal) {
		case 1:
			return traversal.RootName(), nil
		case 2:
			if alias, ok := traversal[1].(hcl.TraverseAttr); ok {
				return traversal.RootName() + providerSlotSeparator + alias.Name, nil
			}
		}
	} else if value, d := key.Value(nil); !d.HasErrors() && !value.IsNull() && value.Type() == cty.String {
		// Preserve support for quoted literal slot names.
		name, alias, hasAlias := strings.Cut(value.AsString(), providerSlotSeparator)
		if hclsyntax.ValidIdentifier(name) && validProviderAlias(alias, hasAlias) {
			return value.AsString(), nil
		}
	}
	return "", fmt.Errorf("%s: %w: expected a provider slot name or name.alias", key.Range(), errInvalidProviderSlot)
}

func validProviderAlias(alias string, specified bool) bool {
	return !specified || hclsyntax.ValidIdentifier(alias)
}

func sameProvider(left, right, engine string) bool {
	parse := func(raw string) (registry.Provider, error) {
		if engine == "opentofu" && strings.Count(raw, "/") == 1 {
			raw = "registry.opentofu.org/" + raw
		}
		return registry.ParseProviderSource(raw)
	}
	l, err := parse(left)
	if err != nil || !l.HasKnownNamespace() {
		return false
	}
	r, err := parse(right)
	return err == nil && l.Equals(r)
}

// Terraform's comma-separated constraints are intersections. Between successive
// boundaries the answer is constant for every stable release. Test each boundary,
// its next release, and the implicit upper bounds of pessimistic constraints.
// Only an explicitly pinned prerelease can be selected.
func enforcesVersion(module []string, stack string) bool {
	m, err := constraints.ParseRubyStyleMulti(strings.Join(module, ","))
	if err != nil || len(m) == 0 {
		return false
	}
	s, err := constraints.ParseRubyStyleMulti(stack)
	if err != nil || len(s) == 0 {
		return false
	}
	allowed, required := versions.MeetingConstraints(m), versions.MeetingConstraints(s)
	candidates, unmentioned := constraintBoundaries(slices.Concat(m, s))
	found := false
	for _, v := range candidates {
		withMetadata := v
		withMetadata.Metadata = unmentioned
		for _, probe := range []versions.Version{v, withMetadata, {Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}} {
			if allowed.Has(probe) {
				found = true
				if !required.Has(probe) {
					return false
				}
			}
		}
	}
	return found
}

// constraintBoundaries collects every release at which the result of one of
// the individual comparisons can change.
func constraintBoundaries(specs constraints.IntersectionSpec) ([]versions.Version, versions.VersionExtra) {
	candidates := []versions.Version{{}}
	var longestMetadata int
	for _, c := range specs {
		b := c.Boundary.ConstrainToZero()
		v := versions.Version{Major: b.Major.Num, Minor: b.Minor.Num, Patch: b.Patch.Num, Prerelease: versions.VersionExtra(b.Prerelease), Metadata: versions.VersionExtra(b.Metadata)}
		longestMetadata = max(longestMetadata, len(b.Metadata))
		candidates = append(candidates, v)
		v.Prerelease = ""
		v.Metadata = ""
		candidates = append(candidates, v)
		switch c.Operator {
		case constraints.OpGreaterThanOrEqualMinorOnly:
			candidates = append(candidates, versions.Version{Major: v.Major + 1})
		case constraints.OpGreaterThanOrEqualPatchOnly:
			candidates = append(candidates, versions.Version{Major: v.Major, Minor: v.Minor + 1})
		}
	}
	// Bounds ignore build metadata, but exact matches may select or exclude it.
	// One unmentioned identifier covers every remaining metadata value.
	unmentioned := versions.VersionExtra(strings.Repeat("x", longestMetadata+1))
	return candidates, unmentioned
}
