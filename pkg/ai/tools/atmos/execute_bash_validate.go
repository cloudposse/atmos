package atmos

import (
	"fmt"
	"path"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// maxScriptDepth limits how deeply nested scripts (sh -c, eval, alias, trap, env -S) are checked.
const maxScriptDepth = 8

// shellCommands start a shell that runs a script given with -c, a script file, or standard input.
var shellCommands = map[string]bool{
	"sh":   true,
	"bash": true,
	"zsh":  true,
	"dash": true,
	"ksh":  true,
	"mksh": true,
	"ash":  true,
	"yash": true,
	"posh": true,
	"fish": true,
}

// shellLongOptionsWithValue are long shell options that take the next word as their value.
var shellLongOptionsWithValue = map[string]bool{
	"--rcfile":    true,
	"--init-file": true,
}

// validateShellCommand parses the whole command line and checks every command it would run
// against the denylist: commands in lists and pipelines, subshells, command and process
// substitutions, function bodies, and here-documents, plus the commands started through
// shells (sh -c), eval, alias, trap, find -exec, and wrappers such as env, sudo, and xargs.
// A command name that is built at run time (from variables, substitutions, or patterns)
// is refused because it cannot be checked.
func validateShellCommand(command string) error {
	return checkScript(command, 0)
}

// checkScript parses script and checks every simple command in it.
func checkScript(script string, depth int) error {
	if depth > maxScriptDepth {
		return errUtils.ErrAICommandNestedTooDeep
	}

	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrAICommandParseFailed, err)
	}

	var found error
	syntax.Walk(file, func(node syntax.Node) bool {
		if found != nil {
			return false
		}
		if call, ok := node.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			found = checkCall(call.Args, depth)
		}
		return found == nil
	})
	return found
}

// checkCall checks one command (its name and arguments, without leading assignments).
func checkCall(args []*syntax.Word, depth int) error {
	name, ok := commandName(args[0])
	if !ok {
		return notLiteralError(args[0])
	}

	base := commandBase(name)
	if isDeniedCommand(base) {
		return fmt.Errorf("%w: %s", errUtils.ErrAICommandBlacklisted, base)
	}

	rest := args[1:]
	switch {
	case shellCommands[base]:
		return checkShellCall(rest, depth)
	case base == "eval":
		return checkEvalCall(rest, depth)
	case base == "alias":
		return checkAliasCall(rest, depth)
	case base == "trap":
		return checkTrapCall(rest, depth)
	case base == "find":
		return checkFindCall(rest, depth)
	}

	if spec, ok := commandWrappers[base]; ok {
		return checkWrappedCall(&spec, rest, depth)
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

// shellInvocation is what the options of a shell command line select.
type shellInvocation struct {
	commandMode bool // -c: the first operand is the script.
	stdinMode   bool // -s: the script comes from standard input.
	infoOnly    bool // --version or --help: nothing runs.
	operand     int  // Index of the first operand (len(args) when there is none).
}

// parseShellOptions reads the options of a shell command line up to its first operand.
func parseShellOptions(args []*syntax.Word) (shellInvocation, error) {
	var inv shellInvocation
	for inv.operand = 0; inv.operand < len(args); inv.operand++ {
		word, ok := literalWord(args[inv.operand])
		if !ok {
			return inv, notLiteralError(args[inv.operand])
		}
		switch {
		case word == "--":
			inv.operand++
			return inv, nil
		case word == "--version" || word == "--help":
			inv.infoOnly = true
			return inv, nil
		case len(word) < 2 || (word[0] != '-' && word[0] != '+'):
			return inv, nil
		case strings.HasPrefix(word, "--"):
			if shellLongOptionsWithValue[word] {
				inv.operand++
			}
		default:
			inv.readShortOptions(word)
			// The -o and -O options take the next word as their value.
			if strings.ContainsAny(word[1:], "oO") {
				inv.operand++
			}
		}
	}
	return inv, nil
}

// readShortOptions records -c and -s from a group of short options such as -ec.
func (inv *shellInvocation) readShortOptions(word string) {
	if word[0] != '-' {
		return
	}
	flags := word[1:]
	inv.commandMode = inv.commandMode || strings.Contains(flags, "c")
	inv.stdinMode = inv.stdinMode || strings.Contains(flags, "s")
}

// checkShellCall checks a shell invocation: the -c script is parsed and checked, a script
// file is run as is, and reading the script from standard input is refused.
func checkShellCall(args []*syntax.Word, depth int) error {
	inv, err := parseShellOptions(args)
	if err != nil {
		return err
	}

	switch {
	case inv.infoOnly:
		return nil
	case inv.commandMode:
		if inv.operand >= len(args) {
			return nil
		}
		script, ok := literalWord(args[inv.operand])
		if !ok {
			return notLiteralError(args[inv.operand])
		}
		return checkScript(script, depth+1)
	case inv.stdinMode || inv.operand >= len(args):
		return errUtils.ErrAICommandShellStdin
	default:
		return nil
	}
}

// checkEvalCall checks the script that eval builds from its arguments.
func checkEvalCall(args []*syntax.Word, depth int) error {
	parts := make([]string, 0, len(args))
	for _, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			return notLiteralError(arg)
		}
		parts = append(parts, word)
	}
	if len(parts) > 0 && parts[0] == "--" {
		parts = parts[1:]
	}
	return checkScript(strings.Join(parts, " "), depth+1)
}

// checkAliasCall checks the commands that alias definitions (name=value) would run.
func checkAliasCall(args []*syntax.Word, depth int) error {
	for _, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			return notLiteralError(arg)
		}
		if _, value, found := strings.Cut(word, "="); found {
			if err := checkScript(value, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkTrapCall checks the command that trap runs when the signal arrives.
func checkTrapCall(args []*syntax.Word, depth int) error {
	for _, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			return notLiteralError(arg)
		}
		switch word {
		case "--", "-p", "-l", "-P":
			continue
		}
		return checkScript(word, depth+1)
	}
	return nil
}

// checkFindCall checks the commands that find runs with -exec, -execdir, -ok, and -okdir,
// and refuses -delete.
func checkFindCall(args []*syntax.Word, depth int) error {
	for i, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			continue
		}
		switch word {
		case "-delete":
			return fmt.Errorf("%w: find -delete", errUtils.ErrAICommandBlacklisted)
		case "-exec", "-execdir", "-ok", "-okdir":
			if i+1 < len(args) {
				if err := checkCall(args[i+1:], depth); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
