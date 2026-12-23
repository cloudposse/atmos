package atmos

import (
	"fmt"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// wrapperSpec describes how a command that runs another command reads its arguments.
type wrapperSpec struct {
	// The short field lists single-letter options by letter.
	short map[byte]optionKind
	// The long field lists long options by name, without "--".
	long map[string]optionKind
	// The skipOperands field is the number of operands before the command (the duration for timeout).
	skipOperands int
	// The assignments field allows NAME=value operands before the command (env, sudo).
	assignments bool
	// The dashOption field makes a lone "-" an option (env - is env -i).
	dashOption bool
	// The appendsInput field marks xargs, which adds words from its input to the command.
	appendsInput bool
}

// commandWrappers lists commands that run the command given in their arguments, with the
// options they accept. The wrapped command is checked like any other command.
var commandWrappers = map[string]wrapperSpec{
	"env": {
		short: shortOptions(map[optionKind]string{optFlag: "0iv", optValue: "uC", optScript: "S"}),
		long: longOptions(map[optionKind][]string{
			optFlag:     {"ignore-environment", "null", "debug", "list-signal-handling"},
			optOptional: {"block-signal", "default-signal", "ignore-signal"},
			optValue:    {"unset", "chdir"},
			optScript:   {"split-string"},
		}),
		assignments: true,
		dashOption:  true,
	},
	"sudo": {
		short: shortOptions(map[optionKind]string{
			optFlag: "AbBEeHiKklNnPSsVv", optOptional: "h", optValue: "aCcDgpRrTtUu",
		}),
		long: longOptions(map[optionKind][]string{
			optFlag: {
				"askpass", "background", "bell", "edit", "set-home", "login", "remove-timestamp",
				"reset-timestamp", "list", "non-interactive", "preserve-groups", "stdin", "shell", "validate",
			},
			optOptional: {"preserve-env"},
			optValue: {
				"auth-type", "close-from", "chdir", "group", "host", "login-class", "prompt", "chroot",
				"role", "type", "command-timeout", "other-user", "user",
			},
		}),
		assignments: true,
	},
	"doas":    {short: shortOptions(map[optionKind]string{optFlag: "Lns", optValue: "aCu"})},
	"nohup":   {long: longOptions(nil)},
	"setsid":  {short: shortOptions(map[optionKind]string{optFlag: "cfw"}), long: longOptions(map[optionKind][]string{optFlag: {"ctty", "fork", "wait"}})},
	"builtin": {},
	"busybox": {long: longOptions(map[optionKind][]string{optFlag: {"list", "list-full"}})},
	"command": {short: shortOptions(map[optionKind]string{optFlag: "p", optNoRun: "vV"})},
	"exec":    {short: shortOptions(map[optionKind]string{optFlag: "cl", optValue: "a"})},
	"timeout": {
		short: shortOptions(map[optionKind]string{optFlag: "v", optValue: "sk"}),
		long: longOptions(map[optionKind][]string{
			optFlag:  {"preserve-status", "foreground", "verbose"},
			optValue: {"signal", "kill-after"},
		}),
		skipOperands: 1,
	},
	"nice": {
		// The digits are the obsolete -NUM form of -n NUM.
		short: shortOptions(map[optionKind]string{optFlag: "0123456789", optValue: "n"}),
		long:  longOptions(map[optionKind][]string{optValue: {"adjustment"}}),
	},
	"ionice": {
		short: shortOptions(map[optionKind]string{optFlag: "t", optValue: "cnpPu"}),
		long: longOptions(map[optionKind][]string{
			optFlag:  {"ignore"},
			optValue: {"class", "classdata", "pid", "pgid", "uid"},
		}),
	},
	"stdbuf": {
		short: shortOptions(map[optionKind]string{optValue: "ioe"}),
		long:  longOptions(map[optionKind][]string{optValue: {"input", "output", "error"}}),
	},
	"xargs": {
		short: shortOptions(map[optionKind]string{
			optFlag: "0rtpxo", optOptional: "el", optOptionalPlaceholder: "i",
			optValue: "adELnPs", optPlaceholder: "I",
		}),
		long: longOptions(map[optionKind][]string{
			optFlag:                {"null", "interactive", "no-run-if-empty", "verbose", "show-limits", "exit", "open-tty"},
			optOptional:            {"eof", "max-lines"},
			optOptionalPlaceholder: {"replace"},
			optValue:               {"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "process-slot-var"},
		}),
		appendsInput: true,
	},
	"time": {
		short: shortOptions(map[optionKind]string{optFlag: "apqvV", optValue: "fo"}),
		long: longOptions(map[optionKind][]string{
			optFlag:  {"append", "portability", "quiet", "verbose"},
			optValue: {"format", "output"},
		}),
	},
	"chroot": {
		long: longOptions(map[optionKind][]string{
			optFlag:  {"skip-chdir"},
			optValue: {"userspec", "groups"},
		}),
		skipOperands: 1,
	},
}

// The assignmentPattern regexp matches the start of a NAME=value word. The env and sudo
// commands take any word with "=" after its first character as an assignment, whether NAME
// is a valid variable name or not. A word that starts with "-" is an option, such as
// --split-string=value.
var assignmentPattern = regexp.MustCompile(`^[^=-][^=]*=`)

// assignmentWord reports whether a word is NAME=value after quote removal, whatever the
// value is. Quoted forms ('FOO=bar', 'FOO'=bar) count because the wrapper sees the word
// without its quotes. A value the shell could turn into several words (FOO=$X unquoted,
// "$@", a pattern) is refused, because the extra words would reach the wrapper.
func assignmentWord(word *syntax.Word) (bool, error) {
	if !assignmentPattern.MatchString(literalPrefix(word)) {
		return false, nil
	}
	if !expandsToOneWord(word) {
		return true, notLiteralError(word)
	}
	return true, nil
}

// literalPrefix returns the quote-removed value of the leading parts of a word that are
// literal, up to the first expansion or substitution (also inside double quotes).
func literalPrefix(word *syntax.Word) string {
	var sb strings.Builder
	for _, part := range word.Parts {
		if dbl, ok := part.(*syntax.DblQuoted); ok {
			if !writeLiteralParts(&sb, dbl.Parts) {
				break
			}
			continue
		}
		if !writeLiteralParts(&sb, []syntax.WordPart{part}) {
			break
		}
	}
	return sb.String()
}

// writeLiteralParts writes the quote-removed value of the leading literal parts and reports
// whether all of them were literal.
func writeLiteralParts(sb *strings.Builder, parts []syntax.WordPart) bool {
	for _, part := range parts {
		value, ok := literalWord(&syntax.Word{Parts: []syntax.WordPart{part}})
		if !ok {
			return false
		}
		sb.WriteString(value)
	}
	return true
}

// expandsToOneWord reports whether a word always expands to exactly one word: it has no
// unquoted expansion, substitution or pattern, and nothing inside double quotes that
// expands to several words.
func expandsToOneWord(word *syntax.Word) bool {
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if hasPatternChars(p.Value) {
				return false
			}
		case *syntax.SglQuoted:
		case *syntax.DblQuoted:
			if !quotedPartsAreOneWord(p.Parts) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// quotedPartsAreOneWord reports whether the parts inside double quotes expand to one word.
// "$@", "${a[@]}", "${!prefix@}", and expansions with operators are refused.
func quotedPartsAreOneWord(parts []syntax.WordPart) bool {
	for _, part := range parts {
		param, ok := part.(*syntax.ParamExp)
		if !ok {
			continue
		}
		if param.Param == nil || param.Param.Value == "@" || param.Index != nil ||
			param.Names != 0 || param.Exp != nil {
			return false
		}
	}
	return true
}

// wrapperScan walks the arguments of a wrapper to find the command it runs.
type wrapperScan struct {
	spec        *wrapperSpec
	args        []*syntax.Word
	ctx         checkContext
	optionsDone bool
	operands    int
	placeholder string
}

// checkWrappedCall finds the command a wrapper runs and checks it.
func checkWrappedCall(spec *wrapperSpec, args []*syntax.Word, ctx checkContext) error {
	scan := wrapperScan{spec: spec, args: args, ctx: ctx}
	for i := 0; i < len(args); i++ {
		last, done, err := scan.step(i)
		if done {
			return err
		}
		i = last
	}
	return noCommand(ctx)
}

// noCommand handles a wrapper with no command. That is fine, except under xargs, which
// would take the command from its input.
func noCommand(ctx checkContext) error {
	if ctx.fromInput {
		return fmt.Errorf("%w: a wrapper without a command", errUtils.ErrAICommandFromInput)
	}
	return nil
}

// step reads the word at index i. It returns the index of the last word it used, and done
// when the call is decided: the wrapped command was found and checked, a word cannot be
// known before it runs, or the wrapper runs nothing.
func (s *wrapperScan) step(i int) (last int, done bool, err error) {
	if isAssignment, assignErr := s.assignment(i); isAssignment || assignErr != nil {
		return i, assignErr != nil, assignErr
	}
	word, ok := literalWord(s.args[i])
	if !ok {
		return i, true, notLiteralError(s.args[i])
	}
	if s.optionsDone || !s.isOptionWord(word) {
		return s.operand(i)
	}
	switch word {
	case endOfOptions:
		s.optionsDone = true
		return i, false, nil
	case "-":
		return i, false, nil
	}
	return s.option(word, i)
}

// assignment reports whether the word at index i is a NAME=value word the wrapper takes
// before its operands, and refuses one whose value can split into several words.
func (s *wrapperScan) assignment(i int) (bool, error) {
	if !s.spec.assignments || s.operands > 0 {
		return false, nil
	}
	return assignmentWord(s.args[i])
}

// isOptionWord reports whether a word is an option (or "--") of the wrapper. A lone "-" is
// an option only where the wrapper takes it as one.
func (s *wrapperScan) isOptionWord(word string) bool {
	if word == "-" {
		return s.spec.dashOption
	}
	return len(word) > 1 && word[0] == '-'
}

// operand reads the operand at index i, with step's results: operands the wrapper uses
// itself (the timeout duration) are skipped, and the first other one is the command.
func (s *wrapperScan) operand(i int) (last int, done bool, err error) {
	if s.operands < s.spec.skipOperands {
		s.operands++
		return i, false, nil
	}
	return i, true, checkCall(s.args[i:], s.wrappedContext())
}

// wrappedContext returns the context of the wrapped command: under xargs, words from the
// input are added to it, and -I puts input where the placeholder is.
func (s *wrapperScan) wrappedContext() checkContext {
	ctx := s.ctx
	if s.spec.appendsInput {
		ctx.fromInput = true
		if s.placeholder != "" {
			ctx.placeholder = s.placeholder
		}
	}
	return ctx
}

// option reads the option word at index i, with step's results.
func (s *wrapperScan) option(word string, i int) (last int, done bool, err error) {
	opt, err := parseWrapperOption(s.spec, word)
	if err != nil {
		return i, true, err
	}
	switch opt.kind {
	case optNoRun:
		return i, true, nil
	case optScript:
		return i, true, checkSplitString(opt, s.args, i, s.ctx)
	case optValue:
		return s.skipValue(opt, i), false, nil
	case optPlaceholder:
		return s.readPlaceholder(opt, i)
	case optOptionalPlaceholder:
		s.placeholder = defaultPlaceholder
		if opt.attached {
			s.placeholder = opt.value
		}
	}
	return i, false, nil
}

// skipValue returns the index of the last word an option with a value uses.
func (s *wrapperScan) skipValue(opt parsedOption, i int) int {
	if opt.attached {
		return i
	}
	return i + 1
}

// readPlaceholder reads the value of xargs -I, which must be written out.
func (s *wrapperScan) readPlaceholder(opt parsedOption, i int) (last int, done bool, err error) {
	if opt.attached {
		s.placeholder = opt.value
		return i, false, nil
	}
	if i+1 >= len(s.args) {
		return i, false, nil
	}
	value, ok := literalWord(s.args[i+1])
	if !ok {
		return i, true, notLiteralError(s.args[i+1])
	}
	s.placeholder = value
	return i + 1, false, nil
}

// checkSplitString checks env -S. Its value is split into words that take the place of the
// option, so the value and the words after it are checked again as one env command line.
// Only plain words are accepted, because env -S has its own quoting, escapes, comments, and
// ${VAR} expansion, which differ from the shell's.
func checkSplitString(opt parsedOption, args []*syntax.Word, i int, ctx checkContext) error {
	value, next := opt.value, i+1
	if !opt.attached {
		if next >= len(args) {
			return noCommand(ctx)
		}
		word, ok := literalWord(args[next])
		if !ok {
			return notLiteralError(args[next])
		}
		value, next = word, next+1
	}
	if !isPlainSplitString(value) {
		return fmt.Errorf("%w: %q", errUtils.ErrAICommandSplitStringNotPlain, value)
	}

	var sb strings.Builder
	sb.WriteString("env ")
	sb.WriteString(value)
	printer := syntax.NewPrinter()
	for _, arg := range args[next:] {
		sb.WriteString(" ")
		if err := printer.Print(&sb, arg); err != nil {
			return notLiteralError(arg)
		}
	}
	return checkScript(sb.String(), ctx.deeper())
}

// The plainSplitStringChars string lists the characters, besides letters and digits, that
// env -S and the shell both read as plain text.
const plainSplitStringChars = "-_./=:,+@%^ \t"

// isPlainSplitString reports whether an env -S value is only plain words separated by
// spaces or tabs.
func isPlainSplitString(value string) bool {
	for _, c := range value {
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum && !strings.ContainsRune(plainSplitStringChars, c) {
			return false
		}
	}
	return true
}
