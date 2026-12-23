package condition

import (
	"fmt"
	"strings"

	"github.com/google/cel-go/cel"
)

func compileCEL(expr string) (*cel.Ast, error) {
	env, err := conditionCELEnv()
	if err != nil {
		return nil, err
	}
	ast, issues := env.Compile(expr)
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("%w: invalid CEL expression %q: %w", ErrInvalidWhenCondition, expr, issues.Err())
	}
	if ast.OutputType() != cel.BoolType {
		return nil, fmt.Errorf("%w: CEL expression %q returns %s, expected bool", ErrInvalidWhenCondition, expr, ast.OutputType())
	}
	return ast, nil
}

func conditionCELEnv() (*cel.Env, error) {
	celEnvOnce.Do(func() {
		celEnv, celEnvErr = cel.NewEnv(
			cel.Variable("ci", cel.BoolType),
			cel.Variable("status", cel.StringType),
			cel.Variable("stack", cel.StringType),
			cel.Variable("component", cel.StringType),
			cel.Variable("workflow", cel.StringType),
			cel.Variable("step", cel.StringType),
			cel.Variable("hook", cel.StringType),
			cel.Variable("event", cel.StringType),
			cel.Variable("tags", cel.ListType(cel.StringType)),
			cel.Variable("labels", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("env", cel.MapType(cel.StringType, cel.StringType)),
			cel.Variable("answers", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("os", cel.StringType),
			cel.Variable("arch", cel.StringType),
			cel.Variable("platform", cel.StringType),
			cel.Variable("checksum", cel.MapType(cel.StringType, cel.BoolType)),
			cel.Variable("timestamp", cel.MapType(cel.StringType, cel.BoolType)),
			cel.Variable("preconditions", cel.MapType(cel.StringType, cel.BoolType)),
			cel.Variable("sources", cel.ListType(cel.MapType(cel.StringType, cel.DynType))),
			cel.Variable("artifacts", cel.ListType(cel.MapType(cel.StringType, cel.DynType))),
			cel.Variable("matrix", cel.MapType(cel.StringType, cel.StringType)),
			cel.Variable("flags", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("arguments", cel.MapType(cel.StringType, cel.StringType)),
		)
		if celEnvErr != nil {
			celEnvErr = fmt.Errorf("%w: failed to initialize CEL environment: %w", ErrInvalidWhenCondition, celEnvErr)
		}
	})
	return celEnv, celEnvErr
}

//nolint:gocritic // Public compatibility API keeps Context by value.
func (ctx Context) activation() map[string]any {
	tags := ctx.Tags
	if tags == nil {
		tags = []string{}
	}
	labels := ctx.Labels
	if labels == nil {
		labels = map[string]any{}
	}
	env := ctx.Env
	if env == nil {
		env = map[string]string{}
	}
	answers := ctx.Answers
	if answers == nil {
		answers = map[string]any{}
	}
	matrix := ctx.Matrix
	if matrix == nil {
		matrix = map[string]string{}
	}
	flags := ctx.Flags
	if flags == nil {
		flags = map[string]any{}
	}
	arguments := ctx.Arguments
	if arguments == nil {
		arguments = map[string]string{}
	}
	activation := map[string]any{
		"ci":            ctx.CI,
		"status":        ctx.Status,
		"stack":         ctx.Stack,
		"component":     ctx.Component,
		"workflow":      ctx.Workflow,
		"step":          ctx.Step,
		"hook":          ctx.Hook,
		"event":         ctx.Event,
		"env":           env,
		"labels":        labels,
		"tags":          tags,
		"answers":       answers,
		"os":            ctx.OS,
		"arch":          ctx.Arch,
		"platform":      ctx.Platform,
		"checksum":      map[string]bool{"changed": ctx.ChecksumChanged},
		"timestamp":     map[string]bool{"changed": ctx.TimestampChanged},
		"preconditions": map[string]bool{"success": ctx.PreconditionsSuccess},
		"sources":       fileFactsOrEmpty(ctx.Sources),
		"artifacts":     fileFactsOrEmpty(ctx.Artifacts),
		"matrix":        matrix,
		"flags":         flags,
		"arguments":     arguments,
	}
	if ctx.TagsUnavailable {
		// Missing activation data raises a CEL evaluation error, including for negative membership.
		delete(activation, "tags")
	}
	return activation
}

// fileFactsOrEmpty converts FileFacts to the []map[string]any shape CEL's list-of-maps adapter
// expects, or an empty (non-nil) slice -- CEL's list type adapter rejects a nil slice, so a step
// with no inputs.sources/artifacts.paths must still activate cleanly.
func fileFactsOrEmpty(facts []FileFact) []map[string]any {
	records := make([]map[string]any, len(facts))
	for i, f := range facts {
		records[i] = map[string]any{"path": f.Path, "mtime": f.Mtime, "checksum": f.Checksum}
	}
	return records
}

func celMentionsIdentifier(expr, ident string) bool {
	// A `.` is kept as part of the token (not a delimiter), so a dotted field-selection chain
	// like "checksum.changed" tokenizes as one token, not two. Match both a bare identifier
	// (e.g. "status") and an identifier used as the root of a field-selection chain (e.g.
	// "checksum" in "checksum.changed"), since freshness facts are exposed as small maps
	// (checksum.changed, timestamp.changed, preconditions.success) rather than flat scalars.
	// String literals are data, not references: `env['MODE'] == 'status'` compares a value to the
	// text "status" and must not count as using the `status` identifier, so the scan runs on a copy
	// of the expression with every literal blanked out.
	prefix := ident + "."
	for _, token := range strings.FieldsFunc(blankCELStringLiterals(expr), isNotCELIdentifierRune) {
		if token == ident || strings.HasPrefix(token, prefix) {
			return true
		}
	}
	// The token scan above can't see CEL's bracket/index syntax: a map access like
	// answers["derived"] sits between a `[` and a quote character, both of which split it
	// into separate "answers" and "derived" tokens rather than one "answers.derived" token,
	// so it never matches the dotted-chain form above. Only meaningful when ident itself is
	// a dotted chain (e.g. "answers.derived") -- a bare ident (e.g. "status") has no map
	// access to look for.
	if root, member, ok := strings.Cut(ident, "."); ok {
		return celMentionsBracketAccess(expr, root, member)
	}
	return false
}

func isNotCELIdentifierRune(r rune) bool {
	return r != '_' &&
		r != '.' &&
		(r < '0' || r > '9') &&
		(r < 'A' || r > 'Z') &&
		(r < 'a' || r > 'z')
}

// celMentionsBracketAccess reports whether expr contains root[<quote>member<quote>] --
// CEL's bracket/index syntax for the same map access celMentionsIdentifier's token scan
// already recognizes in dotted form (root.member). Deliberately a textual scan, not a CEL
// AST walk, mirroring this package's existing token-based approach -- expr is already known
// to be valid, compiled CEL by the time this runs (Condition.UnmarshalYAML compiles it via
// compileCEL), so a well-formed string literal is guaranteed once a quote character is found.
func celMentionsBracketAccess(expr, root, member string) bool {
	search := expr
	for {
		idx := strings.Index(search, root)
		if idx < 0 {
			return false
		}
		before := search[:idx]
		after := search[idx+len(root):]
		// root must be a standalone identifier token, not a substring of a longer one
		// (e.g. "myanswers" must not match root "answers").
		if len(before) == 0 || isNotCELIdentifierRune(rune(before[len(before)-1])) {
			if matchesBracketMember(after, member) {
				return true
			}
		}
		search = after
	}
}

// matchesBracketMember reports whether rest starts with a bracket-index access of member
// as a quoted string literal (e.g. `["derived"]` or `['derived']`), allowing whitespace
// around the brackets and quotes the way CEL itself does.
func matchesBracketMember(rest, member string) bool {
	rest = strings.TrimLeft(rest, " \t")
	rest, ok := strings.CutPrefix(rest, "[")
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " \t")
	if rest == "" {
		return false
	}
	quote := rest[0]
	if quote != '"' && quote != '\'' {
		return false
	}
	rest = rest[1:]
	closeIdx := strings.IndexByte(rest, quote)
	if closeIdx < 0 || rest[:closeIdx] != member {
		return false
	}
	rest = strings.TrimLeft(rest[closeIdx+1:], " \t")
	return strings.HasPrefix(rest, "]")
}

// blankCELStringLiterals returns expr with each CEL string literal and each // comment replaced by
// a single space, so an identifier scan only sees code. It handles single, double and triple quotes,
// backslash escapes, and raw literals (r"..."), where a backslash does not escape. A comment runs to
// the end of its line (LF), as in the CEL grammar, so a quote inside it does not open a literal, and
// // inside a literal is not a comment. A backtick-escaped field name, such as env.`a//b`, is kept as
// one identifier segment, so its slashes are not a comment. An unterminated literal blanks the rest
// of the expression; CEL compilation has already rejected such input.
func blankCELStringLiterals(expr string) string {
	var b strings.Builder
	b.Grow(len(expr))
	for i := 0; i < len(expr); {
		c := expr[i]
		if c == '`' {
			i = writeCELEscapedField(&b, expr, i)
			continue
		}
		if strings.HasPrefix(expr[i:], "//") {
			i = celCommentEnd(expr, i)
			b.WriteByte(' ')
			continue
		}
		if c != '"' && c != '\'' {
			b.WriteByte(c)
			i++
			continue
		}
		quote := expr[i : i+1]
		if strings.HasPrefix(expr[i:], strings.Repeat(quote, 3)) {
			quote = expr[i : i+3]
		}
		raw := i > 0 && (expr[i-1] == 'r' || expr[i-1] == 'R')
		i = celStringLiteralEnd(expr, i+len(quote), quote, raw)
		b.WriteByte(' ')
	}
	return b.String()
}

// celStringLiteralEnd returns the index just past the closing quote of a literal whose content
// starts at start, or len(expr) when the literal is not closed.
func celStringLiteralEnd(expr string, start int, quote string, raw bool) int {
	for j := start; j < len(expr); {
		if !raw && expr[j] == '\\' {
			j += 2
			continue
		}
		if strings.HasPrefix(expr[j:], quote) {
			return j + len(quote)
		}
		j++
	}
	return len(expr)
}

// celCommentEnd returns the index of the LF that ends the comment starting at start, or len(expr)
// when the comment runs to the end of the expression. A CR alone does not end a CEL comment; in a
// CRLF line the CR is part of the comment.
func celCommentEnd(expr string, start int) int {
	if nl := strings.IndexByte(expr[start:], '\n'); nl >= 0 {
		return start + nl
	}
	return len(expr)
}

// writeCELEscapedField writes the backtick-escaped field name that starts at start without its
// backticks, and returns the index just past the closing backtick. CEL allows letters, digits, '_',
// '.', '-', '/' and spaces in the name; '-', '/' and spaces become '_' so the name stays one
// identifier token (env.`a status` must not read as a bare status). An unclosed name is written
// as-is; CEL compilation has already rejected such input.
func writeCELEscapedField(b *strings.Builder, expr string, start int) int {
	end := strings.IndexByte(expr[start+1:], '`')
	if end < 0 {
		b.WriteString(expr[start:])
		return len(expr)
	}
	for _, r := range expr[start+1 : start+1+end] {
		switch r {
		case '-', '/', ' ':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	return start + end + 2
}
