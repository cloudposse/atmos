package atmos

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The aliasContinuationChars string lists the characters that, at the end of an alias
// value, join the words after the alias to the value as new syntax: a blank (the next
// word is alias-expanded too), a command separator, an opening parenthesis or brace, or a
// backslash.
const aliasContinuationChars = " \t\n;&|({\\!"

// checkAliasValue refuses an alias whose use the check cannot follow. A POSIX shell such
// as dash expands aliases in sh -c, and the words after the alias name are added to its
// value, so the value must not end in a way that turns them into new syntax, and none of
// its commands may be one whose arguments the check reads (a shell, a wrapper, find, eval,
// alias, trap, or the time keyword), because those arguments are only known where the
// alias is used. Every command in the value must also name its executable: an alias that is
// only assignments or redirections leaves the executable to the words after the alias.
func checkAliasValue(value string) error {
	if value == "" || strings.ContainsRune(aliasContinuationChars, rune(value[len(value)-1])) {
		return fmt.Errorf("%w: its value is empty or ends in a blank or separator", errUtils.ErrAICommandAliasUnsupported)
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(value), "")
	if err != nil {
		return parseError(err, syntax.LangBash, true)
	}

	var found error
	syntax.Walk(file, func(node syntax.Node) bool {
		if found == nil && aliasNodeReadsArguments(node) {
			found = fmt.Errorf("%w: its value has a command that takes its executable from later words", errUtils.ErrAICommandAliasUnsupported)
		}
		return found == nil
	})
	return found
}

// aliasNodeReadsArguments reports whether a node of an alias value is a command whose
// arguments the check reads, or a command without an executable (only assignments or
// redirections), which takes its executable from the words after the alias.
func aliasNodeReadsArguments(node syntax.Node) bool {
	switch n := node.(type) {
	case *syntax.TimeClause:
		return true
	case *syntax.Stmt:
		return n.Cmd == nil
	case *syntax.CallExpr:
		if len(n.Args) == 0 {
			return true
		}
		name, ok := commandName(n.Args[0])
		return !ok || readsCommandArguments(commandBase(name))
	}
	return false
}

// readsCommandArguments reports whether the check reads the arguments of a command to find
// the commands it runs.
func readsCommandArguments(base string) bool {
	if _, ok := commandWrappers[base]; ok {
		return true
	}
	switch base {
	case "eval", "alias", "trap", "find":
		return true
	}
	return shellCommands[base]
}
