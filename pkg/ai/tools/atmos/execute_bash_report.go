package atmos

import (
	"errors"
	"fmt"
	"regexp"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The errors for a refused command are logged and returned to the AI client. They say what to
// change without quoting the command, because its words can hold values such as tokens.

// optionNamePattern matches a word that reads as the name of a long option.
var optionNamePattern = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// notLiteralError builds the error for a word whose value cannot be known before it runs.
func notLiteralError(word *syntax.Word) error {
	return fmt.Errorf("%w: a word contains %s", errUtils.ErrAICommandNotLiteral, describeExpansion(word))
}

// describeExpansion names the kind of the outermost expansion in a word.
func describeExpansion(word *syntax.Word) string {
	kind := ""
	syntax.Walk(word, func(node syntax.Node) bool {
		if kind != "" {
			return false
		}
		switch node.(type) {
		case *syntax.ParamExp:
			kind = "a variable"
		case *syntax.CmdSubst:
			kind = "a command substitution"
		case *syntax.ProcSubst:
			kind = "a process substitution"
		case *syntax.ArithmExp:
			kind = "an arithmetic expansion"
		}
		return kind == ""
	})
	if kind == "" {
		return "a pattern or an escape sequence"
	}
	return kind
}

// placeholderError builds the error for a part of a command that contains the string that
// xargs -I or find -exec replaces with input.
func placeholderError(part string) error {
	return fmt.Errorf("%w: %s contains the placeholder", errUtils.ErrAICommandFromInput, part)
}

// unknownShortOptionError builds the error for an option letter that a wrapper does not have.
// The letters after it are left out, because they can be its value.
func unknownShortOptionError(letter byte) error {
	return fmt.Errorf("%w: %q", errUtils.ErrAICommandUnknownOption, "-"+string(rune(letter)))
}

// unknownLongOptionError builds the error for a long option that a wrapper does not have. The
// name is given without its value, and only when it reads as an option name.
func unknownLongOptionError(name string) error {
	if !optionNamePattern.MatchString(name) {
		return fmt.Errorf("%w: a long option", errUtils.ErrAICommandUnknownOption)
	}
	return fmt.Errorf("%w: %q", errUtils.ErrAICommandUnknownOption, endOfOptions+name)
}

// parseError builds the error for a script that a dialect cannot parse. It gives the position,
// but not the parser's message, which can quote the script.
func parseError(err error, dialect syntax.LangVariant, nested bool) error {
	script := "the command"
	if nested {
		script = "a nested script"
	}
	where := ""
	if pos, ok := parseErrorPos(err); ok {
		where = fmt.Sprintf(" at line %d, column %d", pos.Line(), pos.Col())
	}
	return fmt.Errorf("%w: %s is not valid %s syntax%s", errUtils.ErrAICommandParseFailed, script, dialect, where)
}

// parseErrorPos returns the position a parser error points to.
func parseErrorPos(err error) (syntax.Pos, bool) {
	var parseErr syntax.ParseError
	if errors.As(err, &parseErr) {
		return parseErr.Pos, true
	}
	var langErr syntax.LangError
	if errors.As(err, &langErr) {
		return langErr.Pos, true
	}
	return syntax.Pos{}, false
}
