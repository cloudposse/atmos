package ai

import (
	"regexp"
	"strings"
)

// secretBracketKey matches a key that holds a secret and opens a JSON or flow collection ([ or {).
// A YAML tag or anchor (such as !!seq or &keys) may come before the bracket, on the key's line or
// the next. The match includes any quotes around the key and ends right after the opening bracket.
// Group 1 is the key.
var secretBracketKey = regexp.MustCompile(`(?i)(["']?[A-Za-z0-9_.-]*(?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*["']?)[ \t]*[:=][ \t\r\n]*(?:[!&][^\s\[\]{},]*[ \t\r\n]+)*[\[{]`)

// secretFlowMember matches a JSON null, number, or boolean member whose key holds a secret: a
// double-quoted key, a colon, and the value up to the JSON value boundary (a comma that ends the
// member, or a closing bracket followed by another boundary or the end of the line). Group 1 is
// the key and group 2 the boundary.
var secretFlowMember = regexp.MustCompile(`(?im)((?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*")[ \t]*:[ \t]*(?:null|true|false|-?[0-9][0-9.eE+-]*)([ \t]*(?:,[ \t]*(?:\r?$|")|[}\]][ \t]*(?:[,}\]]|\r?$)))`)

// secretFlowPlainMember matches a member of a YAML flow mapping whose key holds a secret and whose
// value is a plain scalar on one line, such as "password: example" in "{password: example, a: b}".
// A plain scalar in a flow collection cannot contain , [ ] { }, so the value ends before the next
// of them. Group 1 is the key and group 2 the boundary.
var secretFlowPlainMember = regexp.MustCompile(`(?i)((?:password|secret|token|api_key|access_key|secret_key)[A-Za-z0-9_.-]*["']?)[ \t]*:[ \t]*[^\s"'\[\]{},!&][^,\[\]{}\n]*?([ \t]*[,}\]])`)

// redactBracketedCollections replaces a JSON or flow collection ([...] or {...}) that is the value
// of a secret key, through its matching closing bracket, even when it spans several lines. An
// unterminated collection is masked to the end of the text.
func redactBracketedCollections(text string) string {
	var out strings.Builder
	scan := &syntaxScanner{text: text}
	pos := 0
	for {
		c, ok := nextSecretCollection(scan, pos)
		if !ok {
			break
		}
		// The key ends before the separator, so a tag or anchor is masked with the value.
		key := text[c.start:c.keyEnd]
		out.WriteString(text[pos:c.start])
		out.WriteString(key + ": " + maskedValue)
		pos = matchingBracketEnd(text, c.open)
		scan.skipTo(pos)
	}
	out.WriteString(text[pos:])
	return out.String()
}

// secretCollection locates a secret key whose value is a bracketed collection: the start and end
// of the key and the index of the opening bracket.
type secretCollection struct {
	start, keyEnd, open int
}

// nextSecretCollection finds the next secret key at or after pos whose value is a bracketed
// collection. Text inside a
// quoted scalar, such as a password that contains "token: [", is not a key and is skipped, so the
// scalar patterns can mask the whole value. The quoted scalar may span several lines.
func nextSecretCollection(scan *syntaxScanner, pos int) (secretCollection, bool) {
	for {
		loc := secretBracketKey.FindStringSubmatchIndex(scan.text[pos:])
		if loc == nil {
			return secretCollection{}, false
		}
		c := secretCollection{start: pos + loc[0], keyEnd: pos + loc[3], open: pos + loc[1] - 1}
		quoteOpen, quoteClose, inside := scan.quotedAt(c.start)
		if !inside && scan.inSkippedText(c.start) {
			// Text in a comment or a block scalar body, such as an example "api_keys: [", is not a key.
			pos = scan.skippedEnd
			continue
		}
		if end, ok := quotedNonKey(scan.text, c); !inside && ok {
			// The match starts at a quote that opens a quoted value, such as "token: [x", not a key.
			pos = end
			continue
		}
		if !inside {
			return c, true
		}
		// The match is the end of a quoted key that contains a space, such as "db password".
		if quoteClose == c.keyEnd-1 {
			c.start = quoteOpen
			return c, true
		}
		pos = quoteClose + 1
	}
}

// quotedNonKey reports whether the match c starts at a quote that does not close at the end of the
// key, so the quote opens a quoted scalar that contains the key-like text, and returns the index
// just past that scalar. An unclosed quote is not a scalar.
func quotedNonKey(text string, c secretCollection) (int, bool) {
	if !isQuote(text[c.start]) {
		return 0, false
	}
	closing := closingQuote(text, c.start)
	if closing == c.keyEnd-1 || closing == len(text) {
		return 0, false
	}
	return closing + 1, true
}

// redactFlowMembers masks JSON null, number, and boolean members, and YAML flow mapping members
// with a plain value, whose key holds a secret, and keeps the sibling fields that follow them on
// the same line. It applies only inside a flow collection ([...] or {...}), such as a JSON
// document or a YAML flow mapping. In YAML block
// context a comma or bracket is part of a plain scalar, so values such as "123, tail" are left to
// secretAssignment, which masks them whole.
func redactFlowMembers(text string) string {
	return redactFlowPattern(redactFlowPattern(text, secretFlowMember), secretFlowPlainMember)
}

// redactFlowPattern masks the matches of pattern that lie inside a flow collection and not inside
// a quoted value. Group 1 of pattern is the key, kept as is, and group 2 the boundary after the
// value, also kept.
func redactFlowPattern(text string, pattern *regexp.Regexp) string {
	matches := pattern.FindAllStringSubmatchIndex(text, -1)
	var out strings.Builder
	scan := &syntaxScanner{text: text}
	last := 0
	for _, m := range matches {
		// A match may start inside its own quoted key ("password": ...), but not inside a quoted value.
		_, closing, quoted := scan.quotedAt(m[0])
		if (quoted && closing != m[3]-1) || scan.depth == 0 {
			continue
		}
		out.WriteString(text[last:m[0]])
		out.WriteString(text[m[2]:m[3]] + ": " + maskedValue + text[m[4]:m[5]])
		last = m[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// matchingBracketEnd returns the index just past the bracket that closes the one at text[open].
// Brackets inside double- or single-quoted scalars and in # comments are ignored. It returns len(text) when nothing
// closes it.
func matchingBracketEnd(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch {
		case opensQuotedScalar(text, i):
			i = closingQuote(text, i)
		case startsComment(text, i):
			i = lineEnd(text, i)
		case text[i] == '[' || text[i] == '{':
			depth++
		case text[i] == ']' || text[i] == '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// opensQuotedScalar reports whether text[i] is a quote that starts a quoted scalar inside a flow
// collection: a double or single quote at the start of the text or after whitespace or one of
// [ { , :. A quote inside a word, such as the apostrophe in "it's", is part of a plain scalar.
// The rule is loose on purpose: a quote taken for an opener can only make the masked range longer.
func opensQuotedScalar(text string, i int) bool {
	if !isQuote(text[i]) {
		return false
	}
	return i == 0 || strings.IndexByte(" \t\r\n[{,:", text[i-1]) >= 0
}

// closingQuote returns the index of the quote that closes the scalar opened at text[open]. In a
// double-quoted scalar a backslash escapes the next character. In a single-quoted scalar two
// single quotes (”) stand for one quote. It returns len(text) when the scalar is not closed.
func closingQuote(text string, open int) int {
	quote := text[open]
	for i := open + 1; i < len(text); i++ {
		switch {
		case quote == '"' && text[i] == '\\':
			i++
		case text[i] != quote:
		case quote == '\'' && i+1 < len(text) && text[i+1] == '\'':
			i++
		default:
			return i
		}
	}
	return len(text)
}

// isQuote reports whether c is a double or single quote.
func isQuote(c byte) bool {
	return c == '"' || c == '\''
}
