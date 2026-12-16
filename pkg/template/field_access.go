package template

import (
	"fmt"
	"text/template/parse"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// FieldAccess describes how a template reads one field of its data.
type FieldAccess struct {
	// Refs are the field paths the template reads, such as ["locals", "name"] for `.locals.name`, for every field.
	Refs []FieldRef
	// Indirect reports whether the template reaches the field in a way Refs does not record as a path under it:
	// the whole field (`index .locals "x"`, `range .locals`), a variable that holds the data (`$.locals.x`,
	// `$scope.locals.x`), or an index over the root data (`index . "locals" "x"`, `index $ "locals" "x"`).
	Indirect bool
}

// InspectFieldAccess parses a template written with the given delimiters and reports the field paths it reads
// and whether it reaches the field `name` indirectly. Functions are not resolved while parsing, so a template
// that calls any function, such as `upper` or `atmos.Component`, is inspected. Text inside a string is not an
// access. A string that is not a template has no access, and one that does not parse is an error.
func InspectFieldAccess(templateStr string, delims delimiters.Delimiters, name string) (FieldAccess, error) {
	defer perf.Track(nil, "template.InspectFieldAccess")()

	if !delims.Contains(templateStr) {
		return FieldAccess{}, nil
	}
	effective := delims.Normalize()
	tree := parse.New("")
	tree.Mode = parse.SkipFuncCheck
	treeSet := map[string]*parse.Tree{}
	if _, err := tree.Parse(templateStr, effective.Left, effective.Right, treeSet); err != nil {
		return FieldAccess{}, fmt.Errorf("%w: %w", errUtils.ErrTemplateParse, err)
	}

	var access FieldAccess
	seen := map[string]bool{}
	for _, parsed := range treeSet {
		walkAST(parsed.Root, func(node parse.Node) {
			if field, ok := node.(*parse.FieldNode); ok && !seen[fieldKey(field.Ident)] {
				seen[fieldKey(field.Ident)] = true
				access.Refs = append(access.Refs, FieldRef{Path: field.Ident})
			}
			access.Indirect = access.Indirect || isIndirectAccess(node, name)
		})
	}
	return access, nil
}

// isIndirectAccess reports whether a node is the whole field `name`, a variable that holds the data and
// descends into `name`, or an `index` call over the root data whose first key is `name`.
func isIndirectAccess(node parse.Node, name string) bool {
	switch n := node.(type) {
	case *parse.FieldNode:
		return len(n.Ident) == 1 && n.Ident[0] == name
	case *parse.VariableNode:
		return len(n.Ident) > 1 && n.Ident[1] == name
	case *parse.CommandNode:
		return isRootIndex(n, name)
	}
	return false
}

// isRootIndex reports whether a command is `index . "name" ...` or `index $ "name" ...`, which reads the field
// `name` from the root data without a field path.
func isRootIndex(command *parse.CommandNode, name string) bool {
	if len(command.Args) < 3 {
		return false
	}
	if fn, ok := command.Args[0].(*parse.IdentifierNode); !ok || fn.Ident != "index" {
		return false
	}
	if !isRootData(command.Args[1]) {
		return false
	}
	key, ok := command.Args[2].(*parse.StringNode)
	return ok && key.Text == name
}

// isRootData reports whether a node can be the root data: the dot, which is the root data outside `range` and
// `with`, or the variable `$`. A dot inside those is counted too, which can only make a caller treat a template
// as reading `name` when it does not.
func isRootData(node parse.Node) bool {
	switch n := node.(type) {
	case *parse.DotNode:
		return true
	case *parse.VariableNode:
		return len(n.Ident) == 1 && n.Ident[0] == "$"
	}
	return false
}
