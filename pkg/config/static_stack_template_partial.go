package config

import (
	"slices"
	"text/template/parse"
)

// staticReferencePath resolves syntactic references to the original root.
// If a branch changes dot, only $ continues to refer to that root.
func (s staticNameInputs) staticReferencePath(node parse.Node) ([]string, bool) {
	switch node := node.(type) {
	case *parse.DotNode:
		return nil, !s.contextKnown
	case *parse.FieldNode:
		return node.Ident, !s.contextKnown
	case *parse.VariableNode:
		if node.Ident[0] == "$" {
			return node.Ident[1:], true
		}
	case *parse.ChainNode:
		if path, ok := s.staticReferencePath(node.Node); ok {
			return append(slices.Clone(path), node.Field...), true
		}
	case *parse.PipeNode:
		if len(node.Cmds) == 1 {
			return s.staticCommandPath(node.Cmds[0])
		}
	}
	return nil, false
}

func (s staticNameInputs) staticCommandPath(node *parse.CommandNode) ([]string, bool) {
	if len(node.Args) == 1 {
		return s.staticReferencePath(node.Args[0])
	}
	path, rest, ok := s.staticIndexPath(node)
	return path, ok && len(rest) == 0
}

// staticIndexPath narrows index to its literal prefix. Any remaining indices
// still need checking as expressions, and cannot select from an open map.
func (s staticNameInputs) staticIndexPath(node *parse.CommandNode) ([]string, []parse.Node, bool) {
	if len(node.Args) < 3 {
		return nil, nil, false
	}
	fn, ok := node.Args[0].(*parse.IdentifierNode)
	if !ok || fn.Ident != "index" {
		return nil, nil, false
	}
	path, ok := s.staticReferencePath(node.Args[1])
	if !ok {
		return nil, nil, false
	}
	path = slices.Clone(path)
	indices := node.Args[2:]
	for i, arg := range indices {
		key, literal := arg.(*parse.StringNode)
		if !literal {
			return path, indices[i:], true
		}
		path = append(path, key.Text)
	}
	return path, nil, true
}
