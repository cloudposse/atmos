package atmos

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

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

// The findExecArgument constant is the word that -exec replaces with the file name.
const findExecArgument = "{}"

// checkFindCall checks the commands that find runs with -exec, -execdir, -ok, and -okdir,
// and refuses the -delete action. Operands of tests (-name -delete) and the words of an
// -exec command are not actions. Under xargs, find is refused: its input would add words
// to the expression, and they could be actions.
func checkFindCall(args []*syntax.Word, ctx checkContext) error {
	if ctx.fromInput {
		return fmt.Errorf("%w: find", errUtils.ErrAICommandFromInput)
	}
	return checkFindArgs(args, ctx)
}

// checkFindArgs checks find arguments (paths and expression).
func checkFindArgs(args []*syntax.Word, ctx checkContext) error {
	for i := 0; i < len(args); i++ {
		last, err := checkFindWord(args, i, ctx)
		if err != nil {
			return err
		}
		i = last
	}
	return nil
}

// checkFindWord checks the find argument at index i and returns the index of the last word
// it used. A word that is not an operand of a test must be written out, so that it is known
// not to be an action. Operands may be quoted expansions (-name "$X"), but each must expand
// to one argument (see argWord).
func checkFindWord(args []*syntax.Word, i int, ctx checkContext) (int, error) {
	word, ok := literalWord(args[i])
	if !ok || findPatternCanBeOption(args[i]) {
		return i, notLiteralError(args[i])
	}
	if containsPlaceholder(args[i], ctx) {
		return i, fmt.Errorf("%w: %s", errUtils.ErrAICommandFromInput, word)
	}
	switch {
	case word == "-delete":
		return i, fmt.Errorf("%w: find -delete", errUtils.ErrAICommandBlacklisted)
	case findExecActions[word]:
		return checkFindExec(args, i, ctx)
	default:
		return checkFindOperands(args, i, findOperandCount(word), ctx)
	}
}

// checkFindOperands checks the count operands after index i and returns the index of the
// last one.
func checkFindOperands(args []*syntax.Word, i, count int, ctx checkContext) (int, error) {
	last := min(i+count, len(args)-1)
	for j := i + 1; j <= last; j++ {
		if _, _, err := argWord(args[j], ctx); err != nil {
			return i, err
		}
	}
	return i + count, nil
}

// checkFindExec checks the command of the -exec action at index i and returns the index of
// the word that ends it. Each word of the command must expand to one argument. A quoted
// word that is only known at run time could still be the ";" that ends the command, so the
// words after such a word are also checked as find arguments. The command is checked with
// {} as the placeholder that find fills in, so {} cannot be part of a command name, a
// script, or a wrapper option.
func checkFindExec(args []*syntax.Word, i int, ctx checkContext) (int, error) {
	end, dynamic := findExecEnd(args, i+1)
	if end == i+1 {
		return end, nil
	}
	for _, word := range args[i+1 : end] {
		if _, _, err := argWord(word, ctx); err != nil {
			return i, err
		}
	}
	execCtx := checkContext{depth: ctx.depth, placeholder: findExecArgument}
	if err := checkCall(args[i+1:end], execCtx); err != nil {
		return i, err
	}
	if dynamic >= 0 {
		if err := checkFindArgs(args[dynamic+1:end], ctx); err != nil {
			return i, err
		}
	}
	return end, nil
}

// findExecEnd returns the index of the word that ends an -exec command: ";", or "+" right
// after "{}". It returns len(args) when the command is not terminated. It also returns the
// index of the first word whose value is only known at run time, or -1.
func findExecEnd(args []*syntax.Word, start int) (end, dynamic int) {
	dynamic = -1
	previous := ""
	for j := start; j < len(args); j++ {
		word, ok := literalWord(args[j])
		if !ok || isFindPattern(args[j]) {
			if dynamic < 0 {
				dynamic = j
			}
			previous = ""
			continue
		}
		if word == ";" || (word == "+" && previous == findExecArgument) {
			return j, dynamic
		}
		previous = word
	}
	return len(args), dynamic
}

// isFindPattern reports whether a find argument has unquoted glob or brace patterns, which
// the shell may expand to other words. The {} of -exec is not a pattern.
func isFindPattern(word *syntax.Word) bool {
	if len(word.Parts) == 1 {
		if lit, ok := word.Parts[0].(*syntax.Lit); ok && lit.Value == findExecArgument {
			return false
		}
	}
	for _, part := range word.Parts {
		if lit, ok := part.(*syntax.Lit); ok && hasPatternChars(lit.Value) {
			return true
		}
	}
	return false
}

// findPatternCanBeOption reports whether a pattern in a find argument could expand to a
// word that starts with "-" (an action such as -delete). A pattern after a plain first
// character, such as stacks/*, cannot.
func findPatternCanBeOption(word *syntax.Word) bool {
	if !isFindPattern(word) {
		return false
	}
	first, ok := word.Parts[0].(*syntax.Lit)
	if !ok || first.Value == "" {
		return true
	}
	return strings.ContainsRune(`-*?[{\`, rune(first.Value[0]))
}
