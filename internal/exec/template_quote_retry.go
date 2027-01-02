package exec

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"strings"
	"text/template"

	goyaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/render"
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
// including when the text does not parse as YAML, or a
// scalar holds actions that cannot be piped (control flow, variable declarations, trim markers).
func escapeSingleQuotedTemplateOutput(text, left, right string) (string, bool) {
	if left == "" || right == "" || !strings.Contains(text, left) {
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

// fileNamespace is the template namespace whose Write method changes files.
const fileNamespace = "file"

// readOnlyFileWrapper wraps inner so that the `file` namespace it returns cannot write. The quote
// repair renders the whole template a second time, and any file the first pass wrote must not be
// written again. Guarding the namespace at run time covers every way a template reaches it,
// including variables (`$f := file`) and parenthesized receivers (`(file).Write`).
func readOnlyFileWrapper(inner render.FuncsWrapper) render.FuncsWrapper {
	return func(funcs template.FuncMap, sources *render.Data) (template.FuncMap, error) {
		if inner != nil {
			var err error
			if funcs, err = inner(funcs, sources); err != nil {
				return nil, err
			}
		}
		constructor, ok := funcs[fileNamespace]
		if !ok {
			return funcs, nil
		}
		result := make(template.FuncMap, len(funcs))
		for name, fn := range funcs {
			result[name] = fn
		}
		result[fileNamespace] = readOnlyFileConstructor(constructor)
		return result, nil
	}
}

// readOnlyFileConstructor wraps a `file` namespace constructor, whether or not policy admission
// already wrapped it (which adds an error result).
func readOnlyFileConstructor(constructor any) func() (any, error) {
	return func() (any, error) {
		value := reflect.ValueOf(constructor)
		if value.Kind() != reflect.Func || value.Type().NumIn() != 0 || value.Type().NumOut() == 0 {
			return nil, fmt.Errorf("%w: unexpected %s namespace constructor %T", errUtils.ErrRenderTemplate, fileNamespace, constructor)
		}
		out := value.Call(nil)
		if err := resultError(out); err != nil {
			return nil, err
		}
		return &readOnlyFileFuncs{namespace: reflect.ValueOf(out[0].Interface())}, nil
	}
}

// readOnlyFileFuncs passes every `file` namespace method through, except Write, which fails.
type readOnlyFileFuncs struct {
	namespace reflect.Value
}

// Read reads a file.
func (f *readOnlyFileFuncs) Read(path any) (string, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.Read")()

	return callFileMethod[string](f.namespace, "Read", path)
}

// Stat describes a file.
func (f *readOnlyFileFuncs) Stat(path any) (os.FileInfo, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.Stat")()

	return callFileMethod[os.FileInfo](f.namespace, "Stat", path)
}

// Exists reports whether a file exists.
func (f *readOnlyFileFuncs) Exists(path any) (bool, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.Exists")()

	return callFileMethod[bool](f.namespace, "Exists", path)
}

// IsDir reports whether a path is a directory.
func (f *readOnlyFileFuncs) IsDir(path any) (bool, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.IsDir")()

	return callFileMethod[bool](f.namespace, "IsDir", path)
}

// ReadDir lists a directory.
func (f *readOnlyFileFuncs) ReadDir(path any) ([]string, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.ReadDir")()

	return callFileMethod[[]string](f.namespace, "ReadDir", path)
}

// Walk lists a directory tree.
func (f *readOnlyFileFuncs) Walk(path any) ([]string, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.Walk")()

	return callFileMethod[[]string](f.namespace, "Walk", path)
}

// Write fails: a retry must not change files.
func (f *readOnlyFileFuncs) Write(path, _ any) (string, error) {
	defer perf.Track(nil, "exec.readOnlyFileFuncs.Write")()

	return "", fmt.Errorf("%w: %s.Write(%v) is not repeated when template output is re-rendered to escape quotes",
		errUtils.ErrRenderTemplate, fileNamespace, path)
}

// callFileMethod calls method on namespace and converts its first result to T. The native
// namespace and the policy-guarded one differ only in whether a method also returns an error.
func callFileMethod[T any](namespace reflect.Value, method string, args ...any) (T, error) {
	var zero T
	fn := namespace.MethodByName(method)
	if !fn.IsValid() {
		return zero, fmt.Errorf("%w: %s namespace has no method %s", errUtils.ErrRenderTemplate, fileNamespace, method)
	}
	in := make([]reflect.Value, len(args))
	for i := range args {
		in[i] = reflect.ValueOf(&args[i]).Elem()
	}
	out := fn.Call(in)
	if err := resultError(out); err != nil {
		return zero, err
	}
	if len(out) == 0 {
		return zero, nil
	}
	result, _ := out[0].Interface().(T)
	return result, nil
}

// resultError returns the error in the last result of a call, if that result is an error.
func resultError(out []reflect.Value) error {
	if len(out) < 2 { //nolint:mnd // A value and an error.
		return nil
	}
	if err, ok := out[len(out)-1].Interface().(error); ok {
		return err
	}
	return nil
}
