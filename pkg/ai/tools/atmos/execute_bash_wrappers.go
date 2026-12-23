package atmos

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// wrapperSpec describes how a command that runs another command reads its arguments.
type wrapperSpec struct {
	// valueOptions take the next word as their value.
	valueOptions map[string]bool
	// scriptOptions take a command line as their value (env -S).
	scriptOptions map[string]bool
	// noRunOptions make the wrapper print information instead of running the command (command -v).
	noRunOptions map[string]bool
	// shortFlags are the single-letter options that can be grouped in one word (command -pv),
	// and noRunFlags are the ones among them that act like noRunOptions.
	shortFlags string
	noRunFlags string
	// skipOperands is the number of operands before the command (the duration for timeout).
	skipOperands int
	// assignments allows NAME=value operands before the command (env, sudo).
	assignments bool
}

// set builds a lookup set from a list of words.
func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// commandWrappers lists commands that run the command given in their arguments. The
// wrapped command is checked like any other command.
var commandWrappers = map[string]wrapperSpec{
	"env": {
		valueOptions:  set("-u", "--unset", "-C", "--chdir"),
		scriptOptions: set("-S", "--split-string"),
		assignments:   true,
	},
	"sudo": {
		valueOptions: set("-u", "-g", "-h", "-p", "-C", "-D", "-r", "-t", "-U", "-T", "-R",
			"--user", "--group", "--host", "--prompt", "--close-from", "--chdir", "--role",
			"--type", "--other-user", "--command-timeout", "--chroot"),
		assignments: true,
	},
	"doas":    {valueOptions: set("-u", "-C")},
	"nohup":   {},
	"setsid":  {},
	"builtin": {},
	"busybox": {},
	"command": {noRunOptions: set("-v", "-V"), shortFlags: "pvV", noRunFlags: "vV"},
	"exec":    {valueOptions: set("-a")},
	"timeout": {
		valueOptions: set("-s", "--signal", "-k", "--kill-after"),
		skipOperands: 1,
	},
	"nice": {valueOptions: set("-n", "--adjustment")},
	"ionice": {valueOptions: set("-c", "--class", "-n", "--classdata", "-p", "--pid",
		"-P", "--pgid", "-u", "--uid")},
	"stdbuf": {valueOptions: set("-i", "-o", "-e", "--input", "--output", "--error")},
	"xargs": {valueOptions: set("-I", "-L", "-n", "-P", "-s", "-d", "-E", "-a",
		"--arg-file", "--delimiter", "--max-args", "--max-procs", "--max-chars",
		"--max-lines", "--eof", "--process-slot-var")},
	"time": {valueOptions: set("-f", "--format", "-o", "--output")},
	"chroot": {
		valueOptions: set("--userspec", "--groups"),
		skipOperands: 1,
	},
}

// The assignmentPattern regexp matches the start of a NAME=value word. The env and sudo
// commands take any word with "=" after its first character as an assignment, whether NAME
// is a valid variable name or not. A word that starts with "-" is an option, such as
// --split-string=value.
var assignmentPattern = regexp.MustCompile(`^[^=-][^=]*=`)

// isAssignmentWord reports whether a word is NAME=value after quote removal, whatever the
// value is. Quoted forms ('FOO=bar', 'FOO'=bar) count because the wrapper sees the word
// without its quotes; a value that is only known at run time (FOO=$X) counts too.
func isAssignmentWord(word *syntax.Word) bool {
	return assignmentPattern.MatchString(literalPrefix(word))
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

// wrapperScan walks the arguments of a wrapper to find the command it runs.
type wrapperScan struct {
	spec        *wrapperSpec
	args        []*syntax.Word
	depth       int
	optionsDone bool
	operands    int
}

// checkWrappedCall finds the command a wrapper runs and checks it.
func checkWrappedCall(spec *wrapperSpec, args []*syntax.Word, depth int) error {
	scan := wrapperScan{spec: spec, args: args, depth: depth}
	for i := 0; i < len(args); i++ {
		last, done, err := scan.step(i)
		if done {
			return err
		}
		i = last
	}
	return nil
}

// step reads the word at index i. It returns the index of the last word it used, and done
// when the call is decided: the wrapped command was found and checked, a word cannot be
// known before it runs, or the wrapper runs nothing.
func (s *wrapperScan) step(i int) (last int, done bool, err error) {
	if s.isAssignment(i) {
		return i, false, nil
	}
	word, ok := literalWord(s.args[i])
	if !ok {
		return i, true, notLiteralError(s.args[i])
	}
	if s.optionsDone || !isWrapperOptionWord(word) {
		return s.operand(i)
	}
	if word == endOfOptions {
		s.optionsDone = true
		return i, false, nil
	}
	return s.option(word, i)
}

// isAssignment reports whether the word at index i is a NAME=value word the wrapper takes
// before its operands.
func (s *wrapperScan) isAssignment(i int) bool {
	return s.spec.assignments && s.operands == 0 && isAssignmentWord(s.args[i])
}

// isWrapperOptionWord reports whether a word is an option (or "--") of a wrapper.
func isWrapperOptionWord(word string) bool {
	return len(word) > 1 && word[0] == '-'
}

// operand reads the operand at index i, with step's results: operands the wrapper uses
// itself (the timeout duration) are skipped, and the first other one is the command.
func (s *wrapperScan) operand(i int) (last int, done bool, err error) {
	if s.operands < s.spec.skipOperands {
		s.operands++
		return i, false, nil
	}
	return i, true, checkCall(s.args[i:], s.depth)
}

// option reads the option word at index i, with step's results.
func (s *wrapperScan) option(word string, i int) (last int, done bool, err error) {
	if s.spec.isNoRunOption(word) {
		return i, true, nil
	}
	if value, isScript := scriptOptionValue(s.spec, word); isScript {
		return i, true, checkSplitString(value, s.args, i, s.depth)
	}
	if s.spec.valueOptions[word] {
		return i + 1, false, nil
	}
	return i, false, nil
}

// isNoRunOption reports whether an option makes the wrapper print information instead of
// running the command, alone (-v) or in a group of short options (-pv).
func (spec *wrapperSpec) isNoRunOption(word string) bool {
	if spec.noRunOptions[word] {
		return true
	}
	if spec.noRunFlags == "" || strings.HasPrefix(word, endOfOptions) {
		return false
	}
	flags := word[1:]
	for _, flag := range flags {
		if !strings.ContainsRune(spec.shortFlags, flag) {
			return false
		}
	}
	return strings.ContainsAny(flags, spec.noRunFlags)
}

// scriptOptionValue reports whether word is a script option and returns its attached value
// (-Svalue or --split-string=value), or an empty string when the value is the next word.
func scriptOptionValue(spec *wrapperSpec, word string) (string, bool) {
	for option := range spec.scriptOptions {
		switch {
		case word == option:
			return "", true
		case strings.HasPrefix(option, endOfOptions) && strings.HasPrefix(word, option+"="):
			return strings.TrimPrefix(word, option+"="), true
		case !strings.HasPrefix(option, endOfOptions) && strings.HasPrefix(word, option):
			return strings.TrimPrefix(word, option), true
		}
	}
	return "", false
}

// checkSplitString checks env -S: its value is split into words that take the place of the
// option, so the value and the words after it are checked again as one env command line.
func checkSplitString(attached string, args []*syntax.Word, i, depth int) error {
	value, next := attached, i+1
	if value == "" {
		if next >= len(args) {
			return nil
		}
		word, ok := literalWord(args[next])
		if !ok {
			return notLiteralError(args[next])
		}
		value, next = word, next+1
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
	return checkScript(sb.String(), depth+1)
}
