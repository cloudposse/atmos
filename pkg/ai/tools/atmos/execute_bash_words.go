package atmos

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
)

// argWord reads an argument that the check interprets: an option or option value of a
// wrapper or shell, an operand a wrapper skips, a find argument, or an -exec argument. The
// word must expand to exactly one argument, because extra words would be read differently
// when the command runs, and it must not contain a placeholder that is filled in with input.
// It returns the value and whether the word is written out: a quoted expansion ("$X") is
// one argument whose value is only known when the command runs.
func argWord(word *syntax.Word, ctx checkContext) (string, bool, error) {
	if !expandsToOneWord(word) {
		return "", false, notLiteralError(word)
	}
	if containsPlaceholder(word, ctx) {
		return "", false, fmt.Errorf("%w: %s", errUtils.ErrAICommandFromInput, printWord(word))
	}
	value, ok := literalWord(word)
	return value, ok, nil
}

// literalArg reads an argument like argWord and also requires it to be written out.
func literalArg(word *syntax.Word, ctx checkContext) (string, error) {
	value, ok, err := argWord(word, ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", notLiteralError(word)
	}
	return value, nil
}

// containsPlaceholder reports whether a word contains the placeholder that xargs -I or
// find -exec fills in with input.
func containsPlaceholder(word *syntax.Word, ctx checkContext) bool {
	return ctx.placeholder != "" && strings.Contains(printWord(word), ctx.placeholder)
}

// printWord returns a word as it is written in the script.
func printWord(word *syntax.Word) string {
	var sb strings.Builder
	if err := syntax.NewPrinter().Print(&sb, word); err != nil {
		return ""
	}
	return sb.String()
}

// commandName returns the value of a word used as a command name. It fails when the
// word is not fully literal or contains unquoted pattern characters (globs or braces).
func commandName(word *syntax.Word) (string, bool) {
	if wordHasPattern(word) {
		return "", false
	}
	return literalWord(word)
}

// wordHasPattern reports whether a word has an unquoted glob or brace expansion. Both are
// matched across the whole word, because a pattern can span quoted or expanded parts
// (r["m"], r{m,"m"}). Those parts, and each escaped character, count as one plain
// character, so quoted and escaped pattern characters stay literal.
func wordHasPattern(word *syntax.Word) bool {
	var shape strings.Builder
	for _, part := range word.Parts {
		lit, ok := part.(*syntax.Lit)
		if !ok {
			shape.WriteByte('q')
			continue
		}
		writePlainEscapes(&shape, lit.Value)
	}
	return hasGlobPattern(shape.String()) || hasBracePattern(shape.String())
}

// writePlainEscapes writes an unquoted literal with each escaped character (a backslash
// and the character after it) replaced by one plain character.
func writePlainEscapes(sb *strings.Builder, raw string) {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' {
			sb.WriteByte('e')
			i++
			continue
		}
		sb.WriteByte(raw[i])
	}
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

// hasGlobPattern reports whether an unquoted literal contains *, ?, or a [...] class.
func hasGlobPattern(raw string) bool {
	openBracket := false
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
		}
	}
	return false
}

// hasBracePattern reports whether an unquoted literal contains a brace expansion such as
// {a,b} or {1..3}, also when braces are nested ({m,{m}}). A brace pair without a list,
// such as the {} of find -exec, is plain text.
func hasBracePattern(raw string) bool {
	var opens []int
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '{':
			opens = append(opens, i)
		case '}':
			if len(opens) == 0 {
				continue
			}
			open := opens[len(opens)-1]
			opens = opens[:len(opens)-1]
			if isBraceList(raw[open+1 : i]) {
				return true
			}
		}
	}
	return false
}

// isBraceList reports whether the text between braces makes a brace expansion.
func isBraceList(inner string) bool {
	return strings.Contains(inner, ",") || strings.Contains(inner, "..")
}

// notLiteralError builds the error for a word whose value cannot be known before it runs.
func notLiteralError(word *syntax.Word) error {
	var sb strings.Builder
	if err := syntax.NewPrinter().Print(&sb, word); err != nil {
		return errUtils.ErrAICommandNotLiteral
	}
	return fmt.Errorf("%w: %s", errUtils.ErrAICommandNotLiteral, sb.String())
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
	if wordHasPattern(word) {
		return false
	}
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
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
