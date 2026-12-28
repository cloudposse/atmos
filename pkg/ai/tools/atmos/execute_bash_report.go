package atmos

import (
	"errors"
	"fmt"

	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The errors for a refused command are logged and returned to the AI client. They say what to
// change without quoting the command, because its words can hold values such as tokens.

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

// unknownOptionError builds the error for an option that a wrapper command does not have. It
// names the wrapper, but not the option: any text can follow a dash.
func unknownOptionError(wrapper string) error {
	return fmt.Errorf("%w: %s has an unknown option", errUtils.ErrAICommandUnknownOption, wrapper)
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
