package ai

import (
	"regexp"
	"strings"
)

// heredocHeader matches an HCL heredoc opener (<<EOT or <<-EOT) that ends its line. Group 1 is
// the delimiter.
var heredocHeader = regexp.MustCompile(`^<<-?([A-Za-z_][A-Za-z0-9_]*)[ \t\r]*(?:\n|$)`)

// syntaxScanner walks YAML, JSON, or HCL text from front to back and tracks the syntax around a
// position: comments, quoted scalars (which may span lines), and the depth of flow collections
// ([...] and {...}). Positions must be queried in increasing order, so each character is
// classified once.
type syntaxScanner struct {
	text  string
	pos   int // Every character before pos has been classified.
	depth int // Flow collection depth at pos.

	// The quoted scalar most recently measured: queries that stay inside it reuse its closing
	// index instead of scanning from the opening quote again, which would be quadratic.
	quoteOpen, quoteClose int
	quoteKnown            bool

	// The token most recently measured by tokenStart: a later query whose token runs into it reuses
	// its start instead of walking back over it again, so a long run of non-blank characters, such
	// as a line of brackets in a plain scalar, is walked once.
	tokenEnd, tokenBegin int
	tokenKnown           bool

	// The text most recently skipped as literal, not structure: a # comment, or a block scalar body
	// from the end of its header line. Key-like text inside it is not a key.
	skippedStart, skippedEnd int

	// The tag or anchor chain most recently classified by startsValue: chainToken is the start of
	// the chain's last token and chainResult whether the chain starts a value. A later query whose
	// chain ends with the same token reuses the result instead of walking the chain again.
	chainToken  int
	chainFlow   bool
	chainResult bool
	chainKnown  bool
}

// quotedAt reports whether text[i] lies inside a quoted scalar that opens before i, and returns the
// indexes of its opening and closing quotes. A quote that is never closed is ignored, so a stray
// quote cannot hide the rest of the text.
func (s *syntaxScanner) quotedAt(i int) (open, closing int, ok bool) {
	for s.pos < i {
		if open, closing, ok = s.step(i); ok {
			return open, closing, true
		}
	}
	return 0, 0, false
}

// inSkippedText reports whether text[i] lies in a # comment or in the body of a YAML block scalar
// (after | or >). That text is literal, so a key-like string in it is not a key. It is valid for a
// position the scanner has already passed with quotedAt.
func (s *syntaxScanner) inSkippedText(i int) bool {
	return s.skippedStart < i && i < s.skippedEnd
}

// skipTo moves the scanner to pos without classifying the text in between. Callers use it to jump
// over a collection that was already masked through its closing bracket.
func (s *syntaxScanner) skipTo(pos int) {
	s.pos = max(s.pos, pos)
}

// step classifies the character at s.pos and moves past it. When that character opens a quoted
// scalar that is still open at target, the scanner stays at the opening quote and reports it.
// A YAML block scalar body (after | or >) is skipped whole, so a quote inside it cannot pair
// with a quote outside it.
func (s *syntaxScanner) step(target int) (open, closing int, ok bool) {
	i := s.pos
	inFlow := s.depth > 0
	switch {
	case startsComment(s.text, i):
		s.skippedStart, s.skippedEnd = i, lineEnd(s.text, i)
		s.pos = s.skippedEnd
	case isQuote(s.text[i]) && s.startsValue(i, inFlow):
		return s.stepQuoted(target)
	case !inFlow && s.startsBlockScalar(i):
		s.skippedStart, s.skippedEnd = lineEnd(s.text, i), blockScalarEnd(s.text, i)
		s.pos = s.skippedEnd
	case s.text[i] == '<':
		s.stepHeredoc(i, inFlow)
	default:
		s.stepFlowBracket(i, inFlow)
	}
	return 0, 0, false
}

// stepHeredoc moves past text[i]. When it opens an HCL heredoc, the scanner moves past the body
// through the terminator line, so a quote or bracket inside the body cannot pair with one after it.
// The body is not recorded as skipped text: key-like text in it is still found and masked. Masking
// literal text is safe, while hiding it would expose YAML keys after a "<<EOT" plain scalar that
// only looks like a heredoc.
func (s *syntaxScanner) stepHeredoc(i int, inFlow bool) {
	m := heredocHeader.FindStringSubmatch(s.text[i:])
	if m == nil || !s.heredocAllowed(i, inFlow) {
		s.pos++
		return
	}
	s.pos = heredocBodyEnd(s.text, i, m[1])
}

// heredocAllowed reports whether a heredoc header at text[i] is where HCL allows one: after an
// equals sign outside brackets (an attribute), or as a value inside braces or brackets (an object
// or tuple element). YAML has no heredocs, and a top-level "key: <<EOT" is a YAML plain scalar.
func (s *syntaxScanner) heredocAllowed(i int, inFlow bool) bool {
	if inFlow {
		return s.startsValue(i, true)
	}
	j := lastNonBlank(s.text, i)
	return j >= 0 && s.text[j] == '='
}

// heredocBodyEnd returns the index just past the terminator line of the heredoc whose header is at
// text[i]: the first following line that holds only the delimiter. It returns len(text) when the
// heredoc is not terminated.
func heredocBodyEnd(text string, i int, delimiter string) int {
	pos := lineEnd(text, i)
	for pos < len(text) {
		next := pos + 1
		end := lineEnd(text, next)
		if strings.TrimSpace(text[next:end]) == delimiter {
			return end
		}
		pos = end
	}
	return len(text)
}

// stepFlowBracket moves past text[i] and updates the flow collection depth when it opens or
// closes a flow collection.
func (s *syntaxScanner) stepFlowBracket(i int, inFlow bool) {
	switch {
	case s.opensFlowCollection(i, inFlow):
		s.depth++
	case inFlow && (s.text[i] == ']' || s.text[i] == '}'):
		s.depth--
	}
	s.pos++
}

// stepQuoted moves past the quoted scalar that opens at s.pos. When the scalar is still open at
// target, the scanner stays at the opening quote and reports the scalar. An unclosed quote is
// treated as an ordinary character.
func (s *syntaxScanner) stepQuoted(target int) (open, closing int, ok bool) {
	i := s.pos
	end := s.closingQuoteFrom(i)
	switch {
	case end == len(s.text):
		s.pos = i + 1
	case end >= target:
		return i, end, true
	default:
		s.pos = end + 1
	}
	return 0, 0, false
}

// closingQuoteFrom returns closingQuote(s.text, open), remembering the result for the scalar that
// opens at open.
func (s *syntaxScanner) closingQuoteFrom(open int) int {
	if !s.quoteKnown || s.quoteOpen != open {
		s.quoteOpen, s.quoteClose, s.quoteKnown = open, closingQuote(s.text, open), true
	}
	return s.quoteClose
}

// startsComment reports whether text[i] starts a comment: a # at the start of the text or after
// whitespace.
func startsComment(text string, i int) bool {
	return text[i] == '#' && (i == 0 || isBlank(text[i-1]))
}

// opensFlowCollection reports whether text[i] is a [ or { that starts a value, which opens a JSON
// array or object or a YAML flow collection. A bracket inside a plain scalar does not.
func (s *syntaxScanner) opensFlowCollection(i int, inFlow bool) bool {
	return (s.text[i] == '[' || s.text[i] == '{') && s.startsValue(i, inFlow)
}

// startsValue reports whether text[i] begins a value rather than sitting inside a plain scalar: it
// is the first character on its line, or it follows a key separator (a colon or an equals sign),
// a block sequence or explicit key indicator (a dash or a question mark) that starts its line, or
// a tag or anchor (such as !!str or &name) that starts a value. Inside a flow collection (inFlow)
// the flow separators [ { , also start a value; in YAML block context they are ordinary characters
// of a plain scalar, such as the comma in "see, {docs". A dash or a question mark inside a plain
// scalar, such as in "see - x", is not an indicator.
func (s *syntaxScanner) startsValue(i int, inFlow bool) bool {
	text := s.text
	first, result := -1, true
	j := lastNonBlank(text, i)
	for j >= 0 && text[j] != '\n' {
		if s.isValueSeparator(j, i, inFlow) {
			break
		}
		k := s.tokenStart(j)
		if text[k] != '!' && text[k] != '&' {
			result = false
			break
		}
		if first < 0 {
			first = k
		}
		if cached, ok := s.cachedChain(k, inFlow); ok {
			result = cached
			break
		}
		j = lastNonBlank(text, k)
	}
	if first >= 0 {
		s.chainToken, s.chainFlow, s.chainResult, s.chainKnown = first, inFlow, result, true
	}
	return result
}

// cachedChain returns the remembered result for a tag or anchor chain whose last token starts at k.
func (s *syntaxScanner) cachedChain(k int, inFlow bool) (result, ok bool) {
	if s.chainKnown && s.chainToken == k && s.chainFlow == inFlow {
		return s.chainResult, true
	}
	return false, false
}

// isValueSeparator reports whether text[j], the last non-blank character before text[i], ends the
// text that a value follows: a key separator (a colon or an equals sign), a flow separator inside
// a flow collection, or a dash or question mark indicator.
func (s *syntaxScanner) isValueSeparator(j, i int, inFlow bool) bool {
	switch c := s.text[j]; c {
	case ':', '=':
		return true
	case '-', '?':
		return isIndicator(s.text, j, i)
	default:
		return inFlow && strings.IndexByte("[{,", c) >= 0
	}
}

// isIndicator reports whether the dash or question mark at text[j] is a YAML block sequence or
// explicit key indicator: a blank follows it (before next, the position that follows it) and only indentation
// or other indicators come before it on its line.
func isIndicator(text string, j, next int) bool {
	if j+1 >= next {
		return false
	}
	p := lastNonBlank(text, j)
	if p < 0 || text[p] == '\n' {
		return true
	}
	return (text[p] == '-' || text[p] == '?') && isIndicator(text, p, j)
}

// startsBlockScalar reports whether text[i] is the | or > header of a YAML block scalar: it
// starts a value, and only indentation or chomping indicators and an optional comment follow it
// on its line.
func (s *syntaxScanner) startsBlockScalar(i int) bool {
	if (s.text[i] != '|' && s.text[i] != '>') || !s.startsValue(i, false) {
		return false
	}
	return blockScalarHeaderEnds(s.text, i+1)
}

// blockScalarHeaderEnds reports whether the rest of a block scalar header, from text[j], holds
// only indentation or chomping indicators, blanks, and an optional comment before the line ends.
func blockScalarHeaderEnds(text string, j int) bool {
	for j < len(text) && strings.IndexByte("-+0123456789", text[j]) >= 0 {
		j++
	}
	for j < len(text) && strings.IndexByte(" \t\r", text[j]) >= 0 {
		j++
	}
	return j == len(text) || text[j] == '\n' || (text[j] == '#' && isBlank(text[j-1]))
}

// blockScalarEnd returns the index of the first line after the block scalar whose header is at
// text[i]: the body is every following line that is blank or indented deeper than the header's
// line. It returns len(text) when the body runs to the end.
func blockScalarEnd(text string, i int) int {
	lineStart := strings.LastIndexByte(text[:i], '\n') + 1
	indent := 0
	for lineStart+indent < len(text) && (text[lineStart+indent] == ' ' || text[lineStart+indent] == '\t') {
		indent++
	}
	pos := lineEnd(text, i)
	for pos < len(text) {
		next := pos + 1
		end := lineEnd(text, next)
		line := text[next:end]
		if strings.TrimSpace(line) != "" && len(line)-len(strings.TrimLeft(line, " \t")) <= indent {
			return next
		}
		pos = end
	}
	return len(text)
}

// lastNonBlank returns the index of the last character before i that is not a space or a tab, or
// -1 when there is none.
func lastNonBlank(text string, i int) int {
	j := i - 1
	for j >= 0 && (text[j] == ' ' || text[j] == '\t') {
		j--
	}
	return j
}

// tokenStart returns the index where the run of non-blank characters that ends at text[j] begins.
// When the run reaches the token measured last, its start is reused rather than walked again.
func (s *syntaxScanner) tokenStart(j int) int {
	if s.tokenKnown && j == s.tokenEnd {
		return s.tokenBegin
	}
	k := j
	for k > 0 && !isBlank(s.text[k-1]) {
		if s.tokenKnown && k-1 == s.tokenEnd {
			k = s.tokenBegin
			break
		}
		k--
	}
	if !s.tokenKnown || j > s.tokenEnd {
		s.tokenEnd, s.tokenBegin, s.tokenKnown = j, k, true
	}
	return k
}

// lineEnd returns the index of the line break at or after i, or len(text) when there is none.
func lineEnd(text string, i int) int {
	if n := strings.IndexByte(text[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(text)
}

// isBlank reports whether c is a space, a tab, or a line break.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}
