package linters

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

const starlarkPackage = "github.com/cloudposse/atmos/pkg/script/starlark"

// StarlarkStderrRule guards the session writer used for captured and task-scoped stderr.
type StarlarkStderrRule struct{}

func (*StarlarkStderrRule) Name() string { return "starlark-stderr" }

func (*StarlarkStderrRule) Doc() string {
	return "Use the writer-aware Atmos UI for Starlark session stderr"
}

func (*StarlarkStderrRule) Check(pass *analysis.Pass, file *ast.File) error {
	if pass.Pkg.Path() != starlarkPackage {
		return nil
	}
	for _, spec := range file.Imports {
		if spec.Path.Value != `"fmt"` {
			continue
		}
		name := "fmt"
		if spec.Name != nil {
			name = spec.Name.Name
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if ok && isFmtStarlarkStderr(call, name) {
				pass.Reportf(call.Pos(), "use ui.New(session.writer(thread, stderrStream)).Writef for masked Starlark stderr")
			}
			return true
		})
	}
	return nil
}

func isFmtStarlarkStderr(call *ast.CallExpr, fmtName string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != fmtName || pkg.Obj != nil {
		return false
	}
	switch sel.Sel.Name {
	case "Fprint", "Fprintf", "Fprintln":
	default:
		return false
	}
	dest, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if !ok || len(dest.Args) != 2 {
		return false
	}
	method, ok := dest.Fun.(*ast.SelectorExpr)
	stream, isIdent := ast.Unparen(dest.Args[1]).(*ast.Ident)
	return ok && method.Sel.Name == "writer" && isIdent && stream.Name == "stderrStream"
}
