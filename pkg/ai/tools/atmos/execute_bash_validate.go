package atmos

import (
	"fmt"
	"path"
	"strings"

	"mvdan.cc/sh/v3/expand"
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
			return fmt.Errorf("%w: %w", errUtils.ErrAICommandParseFailed, err)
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
			spec := commandWrappers["time"]
			return checkWrappedCall(&spec, call.Args, ctx)
		}
	}
	return nil
}

// checkPlaceholder refuses a command name or script that contains the xargs -I placeholder,
// because xargs replaces it with words from its input.
func checkPlaceholder(value string, ctx checkContext) error {
	if ctx.placeholder != "" && strings.Contains(value, ctx.placeholder) {
		return fmt.Errorf("%w: %s", errUtils.ErrAICommandFromInput, value)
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
		return fmt.Errorf("%w: %s", errUtils.ErrAICommandBlacklisted, base)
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
		return checkWrappedCall(&spec, rest, ctx)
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

// commandName returns the value of a word used as a command name. It fails when the
// word is not fully literal or contains unquoted pattern characters (globs or braces).
func commandName(word *syntax.Word) (string, bool) {
	for _, part := range word.Parts {
		if lit, ok := part.(*syntax.Lit); ok && hasPatternChars(lit.Value) {
			return "", false
		}
	}
	return literalWord(word)
}

// literalWord returns the value of a word after quote removal. It fails when the word
// contains parameter expansions, command or process substitutions, arithmetic, or
// extended globs, whose value is only known when the shell runs.
func literalWord(word *syntax.Word) (string, bool) {
	var sb strings.Builder
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			sb.WriteString(unescape(p.Value, ""))
		case *syntax.SglQuoted:
			value, ok := singleQuotedValue(p)
			if !ok {
				return "", false
			}
			sb.WriteString(value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				sb.WriteString(unescape(lit.Value, "$`\"\\\n"))
			}
		default:
			return "", false
		}
	}
	return sb.String(), true
}

// singleQuotedValue returns the value of '...' or, with ANSI-C escapes applied, $'...'.
func singleQuotedValue(part *syntax.SglQuoted) (string, bool) {
	if !part.Dollar {
		return part.Value, true
	}
	value, err := expand.Literal(nil, &syntax.Word{Parts: []syntax.WordPart{part}})
	if err != nil {
		return "", false
	}
	return value, true
}

// unescape removes shell backslash escapes. With an empty escapable set every character
// can be escaped (unquoted text); otherwise only the listed ones can (double quotes). An
// escaped newline is a line continuation and is removed.
func unescape(raw, escapable string) string {
	if !strings.Contains(raw, `\`) {
		return raw
	}
	var sb strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) && (escapable == "" || strings.IndexByte(escapable, raw[i+1]) >= 0) {
			i++
			if raw[i] != '\n' {
				sb.WriteByte(raw[i])
			}
			continue
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

// hasPatternChars reports whether an unquoted literal contains glob or brace patterns.
func hasPatternChars(raw string) bool {
	openBracket, openBrace := false, false
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '*', '?':
			return true
		case '[':
			openBracket = true
		case ']':
			if openBracket {
				return true
			}
		case '{':
			openBrace = true
		case '}':
			if openBrace {
				return true
			}
		}
	}
	return false
}

// notLiteralError builds the error for a word whose value cannot be known before it runs.
func notLiteralError(word *syntax.Word) error {
	var sb strings.Builder
	if err := syntax.NewPrinter().Print(&sb, word); err != nil {
		return errUtils.ErrAICommandNotLiteral
	}
	return fmt.Errorf("%w: %s", errUtils.ErrAICommandNotLiteral, sb.String())
}
