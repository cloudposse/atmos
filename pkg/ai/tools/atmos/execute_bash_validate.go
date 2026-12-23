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
		if inv.readOption(word) {
			return inv, nil
		}
	}
	return inv, nil
}

// readOption applies one word of a shell command line and reports whether the options end
// there (at "--", an operand, or an option that only prints information).
func (inv *shellInvocation) readOption(word string) bool {
	switch {
	case word == endOfOptions:
		inv.operand++
		return true
	case word == "--version" || word == "--help":
		inv.infoOnly = true
		return true
	case !isShellOptionWord(word):
		return true
	case strings.HasPrefix(word, endOfOptions):
		if shellLongOptionsWithValue[word] {
			inv.operand++
		}
	default:
		inv.readShortOptions(word)
	}
	return false
}

// isShellOptionWord reports whether a word sets (-x) or unsets (+x) shell options.
func isShellOptionWord(word string) bool {
	return len(word) >= 2 && (word[0] == '-' || word[0] == '+')
}

// readShortOptions records -c and -s from a group of short options such as -ec, and skips
// the value of -o and -O (or +o and +O), which is the next word.
func (inv *shellInvocation) readShortOptions(word string) {
	if word[0] == '-' {
		flags := word[1:]
		inv.commandMode = inv.commandMode || strings.Contains(flags, "c")
		inv.stdinMode = inv.stdinMode || strings.Contains(flags, "s")
	}
	if strings.ContainsAny(word[1:], "oO") {
		inv.operand++
	}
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
	if len(parts) > 0 && parts[0] == endOfOptions {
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
		case endOfOptions, "-p", "-l", "-P":
			continue
		}
		return checkScript(word, depth+1)
	}
	return nil
}

// findExecActions run the command that follows them, up to ";" (or "+" after "{}").
var findExecActions = map[string]bool{
	"-exec":    true,
	"-execdir": true,
	"-ok":      true,
	"-okdir":   true,
}

// findOperandCounts lists find options and tests that take operands, with how many they take.
// Their operands are data, so a pattern such as -name -delete is not an action.
var findOperandCounts = map[string]int{
	"-name": 1, "-iname": 1, "-path": 1, "-ipath": 1, "-wholename": 1, "-iwholename": 1,
	"-regex": 1, "-iregex": 1, "-regextype": 1, "-lname": 1, "-ilname": 1,
	"-type": 1, "-xtype": 1, "-perm": 1, "-user": 1, "-group": 1, "-uid": 1, "-gid": 1,
	"-size": 1, "-links": 1, "-inum": 1, "-samefile": 1, "-fstype": 1, "-context": 1,
	"-newer": 1, "-anewer": 1, "-cnewer": 1, "-used": 1,
	"-mtime": 1, "-atime": 1, "-ctime": 1, "-mmin": 1, "-amin": 1, "-cmin": 1,
	"-maxdepth": 1, "-mindepth": 1, "-files0-from": 1,
	"-printf": 1, "-fprint": 1, "-fprint0": 1, "-fls": 1, "-fprintf": 2,
}

// findNewerPrefix starts the -newerXY tests (such as -newermt), which take one operand.
const findNewerPrefix = "-newer"

// findOperandCount returns how many operands a find option or test takes.
func findOperandCount(word string) int {
	if n, ok := findOperandCounts[word]; ok {
		return n
	}
	if strings.HasPrefix(word, findNewerPrefix) && len(word) == len(findNewerPrefix)+2 {
		return 1
	}
	return 0
}

// checkFindCall checks the commands that find runs with -exec, -execdir, -ok, and -okdir,
// and refuses the -delete action. Operands of tests (-name -delete) and the words of an
// -exec command are not actions.
func checkFindCall(args []*syntax.Word, depth int) error {
	for i := 0; i < len(args); i++ {
		word, ok := literalWord(args[i])
		if !ok {
			continue
		}
		switch {
		case word == "-delete":
			return fmt.Errorf("%w: find -delete", errUtils.ErrAICommandBlacklisted)
		case findExecActions[word]:
			end := findExecEnd(args, i+1)
			if end > i+1 {
				if err := checkCall(args[i+1:end], depth); err != nil {
					return err
				}
			}
			i = end
		default:
			i += findOperandCount(word)
		}
	}
	return nil
}

// findExecEnd returns the index of the word that ends an -exec command: ";", or "+" right
// after "{}". It returns len(args) when the command is not terminated.
func findExecEnd(args []*syntax.Word, start int) int {
	previous := ""
	for j := start; j < len(args); j++ {
		word, ok := literalWord(args[j])
		if !ok {
			previous = ""
			continue
		}
		if word == ";" || (word == "+" && previous == "{}") {
			return j
		}
		previous = word
	}
	return len(args)
}
