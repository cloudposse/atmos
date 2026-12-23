package atmos

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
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
	case word == endOfOptions || word == "-":
		// A lone "-" ends the options like "--" does.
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
// file is run as is, and reading the script from standard input is refused. Under xargs,
// the script or script file must be written out, because xargs would otherwise supply it.
func checkShellCall(args []*syntax.Word, ctx checkContext) error {
	inv, err := parseShellOptions(args)
	if err != nil {
		return err
	}

	switch {
	case inv.infoOnly:
		return nil
	case inv.stdinMode && !inv.commandMode, inv.operand >= len(args):
		return shellWithoutScript(inv, ctx)
	case inv.commandMode:
		return checkShellScript(args[inv.operand], ctx)
	default:
		return checkScriptFile(args[inv.operand], ctx)
	}
}

// checkShellScript checks the -c script of a shell.
func checkShellScript(word *syntax.Word, ctx checkContext) error {
	script, ok := literalWord(word)
	if !ok {
		return notLiteralError(word)
	}
	if err := checkPlaceholder(script, ctx); err != nil {
		return err
	}
	return checkScript(script, ctx.nested())
}

// checkScriptFile checks the script file a shell runs. The file runs as is; its name only
// matters when xargs -I fills it in.
func checkScriptFile(word *syntax.Word, ctx checkContext) error {
	if ctx.placeholder == "" {
		return nil
	}
	name, ok := literalWord(word)
	if !ok {
		return notLiteralError(word)
	}
	return checkPlaceholder(name, ctx)
}

// shellWithoutScript handles a shell with no script operand: sh -c alone runs nothing, but
// under xargs the input becomes the script, and without -c the shell reads standard input.
func shellWithoutScript(inv shellInvocation, ctx checkContext) error {
	if !inv.commandMode {
		return errUtils.ErrAICommandShellStdin
	}
	if ctx.fromInput {
		return fmt.Errorf("%w: a shell without a -c script", errUtils.ErrAICommandFromInput)
	}
	return nil
}

// checkEvalCall checks the script that eval builds from its arguments.
func checkEvalCall(args []*syntax.Word, ctx checkContext) error {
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
	return checkScript(strings.Join(parts, " "), ctx.nested())
}

// checkAliasCall checks the commands that alias definitions (name=value) would run.
func checkAliasCall(args []*syntax.Word, ctx checkContext) error {
	for _, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			return notLiteralError(arg)
		}
		if _, value, found := strings.Cut(word, "="); found {
			if err := checkScript(value, ctx.nested()); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkTrapCall checks the command that trap runs when the signal arrives.
func checkTrapCall(args []*syntax.Word, ctx checkContext) error {
	for _, arg := range args {
		word, ok := literalWord(arg)
		if !ok {
			return notLiteralError(arg)
		}
		switch word {
		case endOfOptions, "-p", "-l", "-P":
			continue
		}
		return checkScript(word, ctx.nested())
	}
	return nil
}
