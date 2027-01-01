package atmos

import (
	"fmt"
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

const (
	// The maxScriptDepth constant limits how deeply nested scripts are checked (for example
	// the script of sh -c, eval, alias, trap or env -S).
	maxScriptDepth = 8
	// The endOfOptions word ends the options of a command. The words after it are operands.
	endOfOptions = "--"
)

// validateShellCommand parses the whole command line and checks every command it would run
// against the denylist: commands in lists and pipelines, subshells, command and process
// substitutions, function bodies, and here-documents, plus the commands started through
// shells (sh -c), eval, alias, trap, find -exec, and wrappers such as env, sudo, and xargs.
// A command name that is built at run time (from variables, substitutions, or patterns)
// is refused because it cannot be checked.
func validateShellCommand(command string) error {
	return checkScript(command, checkContext{})
}

// checkContext describes where the command being checked runs.
type checkContext struct {
	// The depth field is the nesting level of the script that contains the command.
	depth int
	// The fromInput field is set under xargs, which adds words from its input to the
	// command, so the command must not take its command or script from there.
	fromInput bool
	// The placeholder field is the xargs -I string that is replaced with input.
	placeholder string
}

// nested returns the context of a script that a command runs (sh -c, eval): it is checked
// on its own, one level deeper.
func (c checkContext) nested() checkContext {
	return checkContext{depth: c.depth + 1}
}

// deeper returns the context of a command line rebuilt from the same command (env -S): one
// level deeper, still under xargs when the command is.
func (c checkContext) deeper() checkContext {
	c.depth++
	return c
}

// scriptDialects are the grammars a script is parsed with. The script runs with sh -c, and
// sh is bash on some systems and a POSIX shell such as dash on others, so it must pass the
// check under both.
var scriptDialects = []syntax.LangVariant{syntax.LangBash, syntax.LangPOSIX}

// checkScript parses script in each dialect and checks every simple command in it. A
// script that one of the dialects cannot parse is refused.
func checkScript(script string, ctx checkContext) error {
	if ctx.depth > maxScriptDepth {
		return errUtils.ErrAICommandNestedTooDeep
	}

	for _, dialect := range scriptDialects {
		file, err := syntax.NewParser(syntax.Variant(dialect)).Parse(strings.NewReader(script), "")
		if err != nil {
			return parseError(err, dialect, ctx.depth > 0)
		}
		if err := checkFile(file, ctx); err != nil {
			return err
		}
	}
	return nil
}

// checkFile checks every simple command in a parsed script.
func checkFile(file *syntax.File, ctx checkContext) error {
	var found error
	syntax.Walk(file, func(node syntax.Node) bool {
		if found != nil {
			return false
		}
		found = checkNode(node, ctx)
		return found == nil
	})
	return found
}

// checkNode checks a command node. The bash grammar reads the time keyword itself, so the
// words after it (time -o out cmd) are checked with the rules of the time command.
func checkNode(node syntax.Node, ctx checkContext) error {
	switch n := node.(type) {
	case *syntax.CallExpr:
		if len(n.Args) > 0 {
			return checkCall(n.Args, ctx)
		}
	case *syntax.TimeClause:
		if n.Stmt == nil {
			return nil
		}
		if call, ok := n.Stmt.Cmd.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			const name = "time"
			spec := commandWrappers[name]
			return checkWrappedCall(name, &spec, call.Args, ctx)
		}
	}
	return nil
}

// checkPlaceholder refuses a command name or script that contains the xargs -I placeholder,
// because xargs replaces it with words from its input.
func checkPlaceholder(value string, ctx checkContext) error {
	if ctx.placeholder != "" && strings.Contains(value, ctx.placeholder) {
		return placeholderError("a command name or script")
	}
	return nil
}

// checkCall checks one command (its name and arguments, without leading assignments).
func checkCall(args []*syntax.Word, ctx checkContext) error {
	name, ok := commandName(args[0])
	if !ok {
		return notLiteralError(args[0])
	}
	if err := checkPlaceholder(name, ctx); err != nil {
		return err
	}

	base := commandBase(name)
	if isDeniedCommand(base) {
		denied, _, _ := strings.Cut(base, ".") // Any text can follow "mkfs.".
		return fmt.Errorf("%w: %s", errUtils.ErrAICommandBlacklisted, denied)
	}

	rest := args[1:]
	switch {
	case shellCommands[base]:
		return checkShellCall(rest, ctx)
	case base == "eval":
		return checkEvalCall(rest, ctx)
	case base == "alias":
		return checkAliasCall(rest, ctx)
	case base == "trap":
		return checkTrapCall(rest, ctx)
	case base == "find":
		return checkFindCall(rest, ctx)
	}

	if spec, ok := commandWrappers[base]; ok {
		return checkWrappedCall(base, &spec, rest, ctx)
	}
	return nil
}

// isDeniedCommand reports whether a command base name is on the denylist.
func isDeniedCommand(base string) bool {
	return blacklistedCommands[base] || strings.HasPrefix(base, "mkfs.")
}

// commandBase returns the lower-case base name of a command (/bin/rm and RM both give rm).
func commandBase(name string) string {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/")))
	return strings.TrimSuffix(base, ".exe")
}
