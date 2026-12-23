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
	"command": {noRunOptions: set("-v", "-V")},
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

// assignmentPattern matches the start of a NAME=value word.
var assignmentPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// isAssignmentWord reports whether a word is NAME=value, whatever the value is.
func isAssignmentWord(word *syntax.Word) bool {
	if len(word.Parts) == 0 {
		return false
	}
	lit, ok := word.Parts[0].(*syntax.Lit)
	return ok && assignmentPattern.MatchString(lit.Value)
}

// checkWrappedCall finds the command a wrapper runs and checks it.
func checkWrappedCall(spec *wrapperSpec, args []*syntax.Word, depth int) error {
	optionsDone := false
	operands := 0
	for i := 0; i < len(args); i++ {
		if spec.assignments && operands == 0 && isAssignmentWord(args[i]) {
			continue
		}
		word, ok := literalWord(args[i])
		if !ok {
			return notLiteralError(args[i])
		}
		if !optionsDone && len(word) > 1 && word[0] == '-' {
			if word == "--" {
				optionsDone = true
				continue
			}
			if spec.noRunOptions[word] {
				return nil
			}
			if value, isScript := scriptOptionValue(spec, word); isScript {
				return checkSplitString(value, args, i, depth)
			}
			if spec.valueOptions[word] {
				i++
			}
			continue
		}
		if operands < spec.skipOperands {
			operands++
			continue
		}
		return checkCall(args[i:], depth)
	}
	return nil
}

// scriptOptionValue reports whether word is a script option and returns its attached value
// (-Svalue or --split-string=value), or an empty string when the value is the next word.
func scriptOptionValue(spec *wrapperSpec, word string) (string, bool) {
	for option := range spec.scriptOptions {
		switch {
		case word == option:
			return "", true
		case strings.HasPrefix(option, "--") && strings.HasPrefix(word, option+"="):
			return strings.TrimPrefix(word, option+"="), true
		case !strings.HasPrefix(option, "--") && strings.HasPrefix(word, option):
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
