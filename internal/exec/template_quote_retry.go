package exec

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	goyaml "gopkg.in/yaml.v3"
)

// quoteFuncName is the helper that escapes a rendered value for a YAML single-quoted scalar.
// It is only added to a render pass that retries after a YAML parse failure, see
// escapeSingleQuotedTemplateOutput.
const quoteFuncName = "atmosYAMLSingleQuote"

// yamlSingleQuote escapes a rendered value so it can sit inside a YAML single-quoted scalar.
func yamlSingleQuote(value any) string {
	if value == nil {
		return "<no value>"
	}
	return strings.ReplaceAll(fmt.Sprint(value), "'", "''")
}

// sideEffectCallPattern matches a call to a template function that changes state outside the
// rendered text. `file.Write` is the only such function in pkg/template/render.
var sideEffectCallPattern = regexp.MustCompile(`\bfile\.Write\b`)

// hasSideEffects reports whether rendering text could change state outside the rendered output.
// Quote repair renders the whole template a second time, which would repeat those changes, so
// it is skipped for such templates.
func hasSideEffects(text string) bool {
	return sideEffectCallPattern.MatchString(text)
}

// templateControlKeywords are the leading words of actions that do not print a value.
var templateControlKeywords = map[string]struct{}{
	"if": {}, "else": {}, "end": {}, "range": {}, "with": {}, "define": {},
	"template": {}, "block": {}, "break": {}, "continue": {},
}

// escapeSingleQuotedTemplateOutput rewrites the YAML document text so that the output of every
// simple action inside a single-quoted scalar is escaped for that scalar.
//
// Component sections are serialized to YAML before they are rendered, and yaml.v3 writes a value
// that starts with the left delimiter as a single-quoted scalar. The rendered output is placed
// inside the quotes as is, so a straight apostrophe in it ends the scalar early and the document
// no longer parses. Rewriting an action `{{ x }}` to `{{ x | atmosYAMLSingleQuote }}` turns each
// apostrophe into the YAML escape `”`, which parses back to the original apostrophe.
//
// The rewrite is only meant for a retry after the plain render produced invalid YAML, so a
// document that already worked is never changed. It returns false when nothing was rewritten,
// including when the text calls a function with side effects, does not parse as YAML, or a
// scalar holds actions that cannot be piped (control flow, variable declarations, trim markers).
func escapeSingleQuotedTemplateOutput(text, left, right string) (string, bool) {
	if left == "" || right == "" || !strings.Contains(text, left) || hasSideEffects(text) {
		return "", false
	}

	var doc goyaml.Node
	if err := goyaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", false
	}

	changed := rewriteSingleQuotedScalars(&doc, left, right)
	if !changed {
		return "", false
	}

	var buf bytes.Buffer
	encoder := goyaml.NewEncoder(&buf)
	encoder.SetIndent(2) //nolint:mnd // Matches the indentation of the serialized component section.
	if err := encoder.Encode(&doc); err != nil {
		return "", false
	}
	if err := encoder.Close(); err != nil {
		return "", false
	}

	return buf.String(), true
}

// rewriteSingleQuotedScalars walks the node tree and rewrites single-quoted scalars in place.
func rewriteSingleQuotedScalars(node *goyaml.Node, left, right string) bool {
	changed := false
	if node.Kind == goyaml.ScalarNode && node.Style&goyaml.SingleQuotedStyle != 0 && strings.Contains(node.Value, left) {
		if value, ok := pipeActionsThroughQuote(node.Value, left, right); ok {
			node.Value = value
			changed = true
		}
	}
	for _, child := range node.Content {
		if rewriteSingleQuotedScalars(child, left, right) {
			changed = true
		}
	}
	return changed
}

// pipeActionsThroughQuote appends the escape helper to every action in value. It returns false
// when any action is not a plain value-printing pipeline.
func pipeActionsThroughQuote(value, left, right string) (string, bool) {
	var out strings.Builder
	rest := value
	found := false
	for {
		start := strings.Index(rest, left)
		if start < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:start])
		body, after, ok := splitAction(rest[start+len(left):], right)
		// An apostrophe in the body is already escaped by the YAML encoding, and re-encoding the
		// body would double it inside the template's string literal, so leave the scalar alone.
		if !ok || !isPrintingAction(body) || strings.Contains(body, "'") {
			return "", false
		}
		out.WriteString(left + strings.TrimSpace(body) + " | " + quoteFuncName + " " + right)
		rest = after
		found = true
	}
	return out.String(), found
}

// splitAction returns the text of an action up to the right delimiter, skipping delimiters that
// appear inside string literals, and the text after the right delimiter.
func splitAction(s, right string) (body, after string, ok bool) {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '`' || c == '\'':
			quote = c
		case strings.HasPrefix(s[i:], right):
			return s[:i], s[i+len(right):], true
		}
	}
	return "", "", false
}

// isPrintingAction reports whether an action body is a pipeline whose value is printed.
func isPrintingAction(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") || strings.HasSuffix(trimmed, "-") ||
		strings.HasPrefix(trimmed, "/*") || strings.Contains(trimmed, ":=") {
		return false
	}
	first := strings.Fields(trimmed)[0]
	if _, control := templateControlKeywords[first]; control {
		return false
	}
	// A bare assignment such as `$x = 1` prints nothing.
	if strings.HasPrefix(first, "$") && len(strings.Fields(trimmed)) > 1 && strings.Fields(trimmed)[1] == "=" {
		return false
	}
	return true
}
