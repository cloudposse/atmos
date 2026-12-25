package template

import (
	"maps"
	"slices"
	"strings"
	"text/template/parse"

	"github.com/cloudposse/atmos/pkg/perf"
)

// StaticFieldRefs returns root-relative dependencies without executing functions.
// Function names are resolved by the evaluator, not by this structural analysis.
// Dynamic scope, whole-root access, and named template calls require full evaluation.
// An optional delimiter pair uses the same syntax as the template evaluator.
func StaticFieldRefs(input string, delimiters ...string) ([]FieldRef, bool) {
	defer perf.Track(nil, "template.StaticFieldRefs")()

	tree, _, ok := parseRequirements(input, delimiters)
	if !ok {
		return nil, false
	}
	var refs []FieldRef
	static := true
	walkAST(tree.Root, func(node parse.Node) {
		switch n := node.(type) {
		case *parse.FieldNode:
			refs = append(refs, FieldRef{Path: n.Ident})
		case *parse.DotNode, *parse.RangeNode, *parse.WithNode, *parse.TemplateNode, *parse.VariableNode:
			static = false
		}
	})
	return refs, static
}

// StaticFunctionNames returns the distinct names of the functions a template calls, in order of first
// appearance, without executing anything. Functions called only inside the named templates it defines
// come last. Callers decide which functions are acceptable. The second
// result is false when the template does not parse. An optional delimiter pair uses the same syntax as
// the template evaluator.
func StaticFunctionNames(input string, delimiters ...string) ([]string, bool) {
	defer perf.Track(nil, "template.StaticFunctionNames")()

	calls, ok := StaticCallNames(input, delimiters...)
	if !ok {
		return nil, false
	}
	var names []string
	for _, call := range calls {
		if name, _, _ := strings.Cut(call, "."); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, true
}

// StaticCallNames is StaticFunctionNames that also names the method called on a function's result, as in
// "file.Read". A namespace used in another way, such as `$f := file`, is returned without a method.
func StaticCallNames(input string, delimiters ...string) ([]string, bool) {
	defer perf.Track(nil, "template.StaticCallNames")()

	tree, defined, ok := parseRequirements(input, delimiters)
	if !ok {
		return nil, false
	}
	var names []string
	add := func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	// walkAST visits a chain right before the function it starts with.
	var chained *parse.IdentifierNode
	collect := func(node parse.Node) {
		switch n := node.(type) {
		case *parse.ChainNode:
			if identifier, isFunction := n.Node.(*parse.IdentifierNode); isFunction && len(n.Field) > 0 {
				chained = identifier
				add(identifier.Ident + "." + n.Field[0])
			}
		case *parse.IdentifierNode:
			if n != chained {
				add(n.Ident)
			}
		}
	}
	walkAST(tree.Root, collect)
	for _, name := range slices.Sorted(maps.Keys(defined)) {
		walkAST(defined[name].Root, collect)
	}
	return names, true
}

// parseRequirements parses a template without checking that its functions exist. It also returns the
// parsed trees by name, including the named templates the input defines.
func parseRequirements(input string, delimiters []string) (*parse.Tree, map[string]*parse.Tree, bool) {
	left, right := "{{", "}}"
	if len(delimiters) != 0 {
		if len(delimiters) != 2 || delimiters[0] == "" || delimiters[1] == "" {
			return nil, nil, false
		}
		left, right = delimiters[0], delimiters[1]
	}
	tree := parse.New("requirements")
	tree.Mode = parse.SkipFuncCheck
	trees := make(map[string]*parse.Tree)
	if _, err := tree.Parse(input, left, right, trees); err != nil {
		return nil, nil, false
	}
	return tree, trees, true
}
