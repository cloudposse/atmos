package hcl

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/hcl/eval"
	hhcl "github.com/terramate-io/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

func TestImportAncestryIsScopedToActiveBranch(t *testing.T) {
	root := &TerramateParser{files: map[string][]byte{"root.tm": nil}}
	left := &TerramateParser{importParent: root, files: map[string][]byte{"left.tm": nil}}
	leaf := &TerramateParser{importParent: left}
	if !leaf.alreadyParsed("root.tm") || !leaf.alreadyParsed("left.tm") {
		t.Fatal("nested import lost an active ancestor")
	}
	right := &TerramateParser{importParent: root}
	if right.alreadyParsed("left.tm") {
		t.Fatal("a completed sibling import is still active")
	}
}

func TestParserDirectoryBounds(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "prod")
	sibling := filepath.Join(parent, "prod-app")
	for _, tc := range []struct {
		base, target string
		inside       bool
	}{
		{root, root, true},
		{root, filepath.Join(root, "child"), true},
		{root, sibling, false},
		{sibling, root, false},
		{root, parent, false},
	} {
		if got := withinDir(tc.base, tc.target); got != tc.inside {
			t.Errorf("withinDir(%q, %q) = %t, want %t", tc.base, tc.target, got, tc.inside)
		}
	}
}

func TestStringListDiagnosticsIdentifyNullElement(t *testing.T) {
	val := cty.TupleVal([]cty.Value{cty.StringVal("one"), cty.NullVal(cty.String)})
	expr := hhcl.StaticExpr(val, hhcl.Range{})
	attr := &hhcl.Attribute{Name: "tags", Expr: expr}
	var tags []string
	if err := assignSet(attr, &tags, val); err == nil || !strings.Contains(err.Error(), "element 1") {
		t.Errorf("assignSet diagnostic = %v", err)
	}
	if _, err := ValueAsStringList(val); err == nil || !strings.Contains(err.Error(), "val[1]") {
		t.Errorf("ValueAsStringList diagnostic = %v", err)
	}
	p := &TerramateParser{evalctx: eval.NewContext(nil)}
	if _, err := p.evalStringList(expr, "command"); err == nil || !strings.Contains(err.Error(), "element 1") {
		t.Errorf("evalStringList diagnostic = %v", err)
	}
}
