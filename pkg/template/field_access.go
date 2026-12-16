package template

import (
	"text/template/parse"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// FieldAccess describes how a template reads one field of its data.
type FieldAccess struct {
	// Refs are the field paths the template reads, such as ["locals", "name"] for `.locals.name`, for every field.
	Refs []FieldRef
	// Indirect reports whether the template reaches the field in a way Refs does not record as a path under it:
	// the whole field (`index .locals "x"`, `range .locals`) or a variable that holds the data (`$.locals.x`,
	// `$scope.locals.x`).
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
		return FieldAccess{}, err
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

// isIndirectAccess reports whether a node is the whole field `name` or a variable that holds the data and
// descends into `name`.
func isIndirectAccess(node parse.Node, name string) bool {
	switch n := node.(type) {
	case *parse.FieldNode:
		return len(n.Ident) == 1 && n.Ident[0] == name
	case *parse.VariableNode:
		return len(n.Ident) > 1 && n.Ident[1] == name
	}
	return false
}
