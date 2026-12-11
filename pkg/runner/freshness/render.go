package freshness

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"text/template/parse"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

const (
	// FieldInputsSources names the inputs.sources field in render errors.
	FieldInputsSources = "inputs.sources"
	// FieldArtifactsPaths names the artifacts.paths field in render errors.
	FieldArtifactsPaths = "artifacts.paths"

	// The unresolvedEnvPrefix and unresolvedEnvSuffix constants enclose the key name of an unresolved env value.
	// The NUL bytes keep the placeholder distinct from real values: a process environment value
	// cannot hold a NUL byte, and file paths cannot either.
	unresolvedEnvPrefix = "\x00atmos-freshness-unresolved:"
	unresolvedEnvSuffix = "\x00"
)

// RenderFunc renders one freshness path pattern as a template, with the same template data and
// delimiters the step's other fields (for example `command`) render with.
type RenderFunc func(pattern string) (string, error)

// PatternRenderer renders the glob patterns of a step's inputs.sources and artifacts.paths before
// the Checker resolves them, so a templated path selects the file the step actually builds from
// instead of being globbed as literal text.
type PatternRenderer struct {
	// StepName names the step in render errors.
	StepName string
	// Delimiters is the template delimiter pair the step renders with. The zero value selects the
	// default pair.
	Delimiters delimiters.Delimiters
	// Render renders one pattern. Nil means the host already rendered the step (for example a
	// lifecycle hook renders its whole step payload), so patterns are only checked for template
	// text that is still present.
	Render RenderFunc
	// Unresolved maps the key of each env value that the host could not resolve before the step
	// runs to the reason. The host stores UnresolvedEnvValue(key) as that key's value, so a
	// rendered pattern that holds the placeholder read the value, through any access form.
	Unresolved map[string]error
	// UnresolvedReads returns the unresolved env keys a pattern reads, found from the template
	// itself, so a read that only steers a branch is caught even though the value never reaches
	// the rendered pattern. Nil skips this check.
	UnresolvedReads func(pattern string) []string
}

// Apply returns a copy of declared whose Inputs.Sources and Artifacts.Paths are rendered. A
// pattern without the opening delimiter is kept as written. A render failure, or a rendered
// pattern that still holds the opening delimiter, is an error naming the step, the field, and the
// pattern, so a template never silently becomes a literal glob that matches nothing. Declared is
// left unchanged; Preconditions is shared as is.
func (r PatternRenderer) Apply(declared StepDeclarations) (StepDeclarations, error) {
	defer perf.Track(nil, "freshness.PatternRenderer.Apply")()

	out := declared
	if declared.Inputs != nil {
		sources, err := r.renderPatterns(FieldInputsSources, declared.Inputs.Sources)
		if err != nil {
			return StepDeclarations{}, err
		}
		inputs := *declared.Inputs
		inputs.Sources = sources
		out.Inputs = &inputs
	}
	if declared.Artifacts != nil {
		paths, err := r.renderPatterns(FieldArtifactsPaths, declared.Artifacts.Paths)
		if err != nil {
			return StepDeclarations{}, err
		}
		artifacts := *declared.Artifacts
		artifacts.Paths = paths
		out.Artifacts = &artifacts
	}
	return out, nil
}

func (r PatternRenderer) renderPatterns(field string, patterns []string) ([]string, error) {
	if patterns == nil {
		return nil, nil
	}
	delims := r.Delimiters.Normalize()
	rendered := slices.Clone(patterns)
	for i, pattern := range patterns {
		if !delims.Contains(pattern) {
			continue
		}
		value, err := r.renderPattern(field, pattern, delims)
		if err != nil {
			return nil, err
		}
		rendered[i] = value
	}
	return rendered, nil
}

// renderPattern renders one templated pattern. It fails when the template reads unresolved env
// values, does not render, or still contains template text afterwards.
func (r PatternRenderer) renderPattern(field, pattern string, delims delimiters.Delimiters) (string, error) {
	if r.UnresolvedReads != nil {
		if keys := r.UnresolvedReads(pattern); len(keys) > 0 {
			return "", r.unresolvedEnvError(field, pattern, keys)
		}
	}
	value, err := r.renderValue(field, pattern)
	if err != nil {
		return "", err
	}
	if keys := UnresolvedEnvKeys(value); len(keys) > 0 {
		return "", r.unresolvedEnvError(field, pattern, keys)
	}
	if delims.Contains(value) {
		return "", r.patternError(field, pattern, nil).
			WithExplanationf("The pattern still contains the template opening `%s` after rendering, so it would be matched as literal text.", delims.Left).
			WithHintf("Check that the template in `%s` uses the configured step delimiters `%s` and `%s`.", field, delims.Left, delims.Right).
			Err()
	}
	return value, nil
}

// renderValue runs the host renderer, mapping a pass that read unresolved env values to the
// unresolved-env error and any other failure to a template error.
func (r PatternRenderer) renderValue(field, pattern string) (string, error) {
	if r.Render == nil {
		return pattern, nil
	}
	value, err := r.Render(pattern)
	if err == nil {
		return value, nil
	}
	var unresolved *UnresolvedReadsError
	if errors.As(err, &unresolved) {
		return "", r.unresolvedEnvError(field, pattern, unresolved.Keys)
	}
	return "", r.patternError(field, pattern, err).
		WithHintf("Fix the template in `%s`, or check that every value it references is set for this step.", field).
		Err()
}

func (r PatternRenderer) patternError(field, pattern string, cause error) *errUtils.ErrorBuilder {
	where := fmt.Sprintf("step %q field %s pattern %q", r.StepName, field, pattern)
	builder := errUtils.Build(errUtils.ErrFreshnessPathTemplate).
		WithContext("step", r.StepName).
		WithContext("field", field).
		WithContext("pattern", pattern)
	if cause != nil {
		return builder.WithCause(fmt.Errorf("%s: %w", where, cause))
	}
	return builder.WithCausef("%s: the rendered pattern still contains template text", where)
}

// UnresolvedReadsError reports that a template render pass read unresolved env keys. A host that
// renders in several passes returns it from the pass that reads them, so a read that only an
// earlier pass's output contains is caught before it steers a branch from a placeholder.
type UnresolvedReadsError struct {
	// Keys lists the unresolved keys the pass read, sorted.
	Keys []string
}

// Error names the unresolved keys.
func (e *UnresolvedReadsError) Error() string {
	defer perf.Track(nil, "freshness.UnresolvedReadsError.Error")()

	return fmt.Sprintf("template reads unresolved env %s", strings.Join(e.Keys, ", "))
}

// unresolvedEnvError reports a pattern that read env values the host could not resolve before the
// step runs.
func (r PatternRenderer) unresolvedEnvError(field, pattern string, keys []string) error {
	causes := make([]error, 0, len(keys))
	for _, key := range keys {
		if cause := r.Unresolved[key]; cause != nil {
			causes = append(causes, cause)
		}
	}
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = fmt.Sprintf("%q", key)
	}
	where := fmt.Sprintf("step %q field %s pattern %q reads env %s", r.StepName, field, pattern, strings.Join(quoted, ", "))
	builder := errUtils.Build(errUtils.ErrFreshnessEnvResolve)
	if len(causes) > 0 {
		builder = builder.WithCausef("%s: %w", where, errors.Join(causes...))
	} else {
		builder = builder.WithCausef("%s", where)
	}
	return builder.
		WithContext("step", r.StepName).
		WithContext("field", field).
		WithContext("pattern", pattern).
		WithContext("env", strings.Join(keys, ", ")).
		WithHintf("The `%s` pattern reads `%s`, which depends on data that is not loaded until the step runs, such as component configuration or a valueCommand result. Build the path from arguments, flags, earlier step results, or env values that use only those.", field, strings.Join(keys, "`, `")).
		Err()
}

// UnresolvedEnvValue returns the placeholder a host stores as the value of env key when the value
// cannot be resolved before the step runs (for example it needs component configuration that is
// loaded later). Later env layers render over it normally: a value that replaces the key drops the
// placeholder, and a value that reads the key carries it forward. A PatternRenderer fails a
// rendered pattern that holds a placeholder, naming the key.
func UnresolvedEnvValue(key string) string {
	defer perf.Track(nil, "freshness.UnresolvedEnvValue")()

	return unresolvedEnvPrefix + key + unresolvedEnvSuffix
}

// UnresolvedEnvKeys returns the sorted, distinct keys of the UnresolvedEnvValue placeholders in
// text.
func UnresolvedEnvKeys(text string) []string {
	defer perf.Track(nil, "freshness.UnresolvedEnvKeys")()

	var keys []string
	for {
		start := strings.Index(text, unresolvedEnvPrefix)
		if start < 0 {
			break
		}
		text = text[start+len(unresolvedEnvPrefix):]
		end := strings.Index(text, unresolvedEnvSuffix)
		if end < 0 {
			break
		}
		if key := text[:end]; !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		text = text[end+len(unresolvedEnvSuffix):]
	}
	sort.Strings(keys)
	return keys
}

// TemplatedPatterns returns the inputs.sources and artifacts.paths patterns of declared that hold
// the opening delimiter of delims, the patterns a PatternRenderer renders. An empty result means
// every freshness pattern is literal, so rendering them needs no template data.
func TemplatedPatterns(declared StepDeclarations, delims delimiters.Delimiters) []string {
	defer perf.Track(nil, "freshness.TemplatedPatterns")()

	delims = delims.Normalize()
	sources, artifacts := sourceAndArtifactPatterns(declared.Inputs, declared.Artifacts)
	var out []string
	for _, pattern := range append(append([]string(nil), sources...), artifacts...) {
		if delims.Contains(pattern) {
			out = append(out, pattern)
		}
	}
	return out
}

// EnvReads reports which `env` keys a template reads, found by walking its parse tree rather than
// its output, so a read that only steers a branch (for example `{{ if eq .env.REGION "x" }}`) is
// found even though the value never appears in the result. Keys lists the keys read through
// static references: `.env.KEY`, `$.env.KEY`, and `index .env "KEY"` (`Env` works the same). Dynamic reports that the
// template may read any key, because it uses the `env` map or the root data as a whole (for
// example `index .env $key`, `range .env`, passing `.` to a function or template, or calling
// `tpl` or a `tmpl` function, which render inline templates with the root data by default).
//
// The name argument is the name the renderer gives the template it executes, so a `define` parses here exactly
// as it does there. Only the templates that name reaches through `template` calls are walked; a
// definition that is never called does not run. A template that does not parse returns the parse
// error; rendering it under the same name fails the same way.
func EnvReads(name, text string, delims delimiters.Delimiters) (keys []string, dynamic bool, err error) {
	defer perf.Track(nil, "freshness.EnvReads")()

	delims = delims.Normalize()
	tree := parse.New(name)
	tree.Mode = parse.SkipFuncCheck
	treeSet := map[string]*parse.Tree{}
	if _, err := tree.Parse(text, delims.Left, delims.Right, treeSet); err != nil {
		return nil, false, err
	}
	walker := &envReadWalker{}
	// A definition named name replaces an empty root, as it does when the template executes.
	root := tree
	if named := treeSet[name]; named != nil {
		root = named
	}
	walker.list(root.Root, true)
	walked := map[string]bool{name: true}
	for i := 0; i < len(walker.calls); i++ {
		called := walker.calls[i]
		if walked[called] {
			continue
		}
		walked[called] = true
		if t := treeSet[called]; t != nil {
			// A called template can receive the root data, so its dot counts as the root.
			walker.list(t.Root, true)
		}
	}
	sort.Strings(walker.keys)
	return walker.keys, walker.dynamic, nil
}

// envReadWalker collects the env reads of a template parse tree (see EnvReads).
type envReadWalker struct {
	keys    []string
	dynamic bool
	// calls lists the templates named by `template` actions, in the order they were found.
	calls []string
}

// envOperand classifies a template operand by what it refers to.
type envOperand int

const (
	operandOther envOperand = iota
	// The operandRoot value is the root template data.
	operandRoot
	// The operandEnv value is the whole `env` map.
	operandEnv
	// The operandEnvKey value is one env key, already recorded.
	operandEnvKey
)

func (w *envReadWalker) add(key string) {
	if !slices.Contains(w.keys, key) {
		w.keys = append(w.keys, key)
	}
}

func (w *envReadWalker) list(list *parse.ListNode, dotIsRoot bool) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		w.node(node, dotIsRoot)
	}
}

func (w *envReadWalker) node(node parse.Node, dotIsRoot bool) {
	switch n := node.(type) {
	case *parse.ActionNode:
		w.escape(w.pipe(n.Pipe, dotIsRoot))
	case *parse.IfNode:
		w.escape(w.pipe(n.Pipe, dotIsRoot))
		w.list(n.List, dotIsRoot)
		w.list(n.ElseList, dotIsRoot)
	case *parse.WithNode:
		// Inside `with`, dot is the pipeline value: still the root only when the pipeline is.
		kind := w.pipe(n.Pipe, dotIsRoot)
		if kind != operandRoot {
			w.escape(kind)
		}
		w.list(n.List, kind == operandRoot)
		w.list(n.ElseList, dotIsRoot)
	case *parse.RangeNode:
		w.escape(w.pipe(n.Pipe, dotIsRoot))
		w.list(n.List, false)
		w.list(n.ElseList, dotIsRoot)
	case *parse.TemplateNode:
		w.calls = append(w.calls, n.Name)
		w.escape(w.pipe(n.Pipe, dotIsRoot))
	case *parse.ListNode:
		w.list(n, dotIsRoot)
	}
}

// pipe walks a pipeline and returns what its value refers to. A value that feeds the next command
// of the pipeline, or that a variable stores, is used as a whole.
func (w *envReadWalker) pipe(pipe *parse.PipeNode, dotIsRoot bool) envOperand {
	if pipe == nil {
		return operandOther
	}
	result := operandOther
	for i, cmd := range pipe.Cmds {
		if i > 0 {
			w.escape(result)
		}
		result = w.command(cmd, dotIsRoot)
	}
	if len(pipe.Decl) > 0 {
		// A variable that holds the root data or the env map can read any key later.
		w.escape(result)
		return operandOther
	}
	return result
}

// command walks one pipeline command and returns what its value refers to. Passing the root data
// or the env map as a whole to a function or method makes the template dynamic.
func (w *envReadWalker) command(cmd *parse.CommandNode, dotIsRoot bool) envOperand {
	if rendersWithRootData(cmd.Args[0]) {
		// The inline template is a string, so its reads cannot be seen here, and it renders with
		// the root data unless another context is passed.
		w.dynamic = true
	}
	if ident, ok := cmd.Args[0].(*parse.IdentifierNode); ok && ident.Ident == "index" && len(cmd.Args) > 1 {
		return w.index(cmd.Args[1:], dotIsRoot)
	}
	if len(cmd.Args) == 1 {
		return w.operand(cmd.Args[0], dotIsRoot)
	}
	for _, arg := range cmd.Args {
		w.escape(w.operand(arg, dotIsRoot))
	}
	return operandOther
}

// escape marks the template dynamic when kind is the root data or the env map, which is then used
// as a whole.
func (w *envReadWalker) escape(kind envOperand) {
	if kind == operandRoot || kind == operandEnv {
		w.dynamic = true
	}
}

// index follows `index <base> "a" "b" ...` through static string keys.
func (w *envReadWalker) index(args []parse.Node, dotIsRoot bool) envOperand {
	kind := w.operand(args[0], dotIsRoot)
	for i, arg := range args[1:] {
		str, ok := arg.(*parse.StringNode)
		switch {
		case !ok:
			// A computed key makes the result unknown, but the remaining keys still run and
			// may read env values themselves, so every one of them is inspected.
			w.escape(kind)
			for _, rest := range args[1+i:] {
				w.escape(w.operand(rest, dotIsRoot))
			}
			return operandOther
		case kind == operandRoot && isEnvRoot(str.Text):
			kind = operandEnv
		case kind == operandEnv:
			w.add(str.Text)
			kind = operandEnvKey
		default:
			kind = operandOther
		}
	}
	return kind
}

// operand classifies one operand and records the env keys it reads.
func (w *envReadWalker) operand(node parse.Node, dotIsRoot bool) envOperand {
	switch n := node.(type) {
	case *parse.DotNode:
		if dotIsRoot {
			return operandRoot
		}
	case *parse.FieldNode:
		if dotIsRoot {
			return w.fields(n.Ident)
		}
	case *parse.VariableNode:
		if n.Ident[0] == "$" {
			return w.fields(n.Ident[1:])
		}
	case *parse.ChainNode:
		return w.chain(n, dotIsRoot)
	case *parse.PipeNode:
		return w.pipe(n, dotIsRoot)
	}
	return operandOther
}

// rendersWithRootData reports whether fn names a function that renders a template with the root
// data by default: `tpl`, or a function of the `tmpl` namespace (for example `tmpl.Inline`).
func rendersWithRootData(fn parse.Node) bool {
	switch n := fn.(type) {
	case *parse.IdentifierNode:
		return n.Ident == "tpl" || n.Ident == "tmpl"
	case *parse.ChainNode:
		ident, ok := n.Node.(*parse.IdentifierNode)
		return ok && ident.Ident == "tmpl"
	}
	return false
}

// isEnvRoot reports whether name is a root data key that holds the env map (`env` or `Env`).
func isEnvRoot(name string) bool {
	return name == "env" || name == "Env"
}

// chain classifies `(<operand>).a.b`, for example `(index . "env").KEY`.
func (w *envReadWalker) chain(n *parse.ChainNode, dotIsRoot bool) envOperand {
	kind := w.operand(n.Node, dotIsRoot)
	switch kind {
	case operandRoot:
		return w.fields(n.Field)
	case operandEnv:
		return w.fields(append([]string{"env"}, n.Field...))
	default:
		return operandOther
	}
}

// fields classifies a field chain that starts at the root data.
func (w *envReadWalker) fields(idents []string) envOperand {
	switch {
	case len(idents) == 0:
		return operandRoot
	case !isEnvRoot(idents[0]):
		return operandOther
	case len(idents) == 1:
		return operandEnv
	default:
		w.add(idents[1])
		return operandEnvKey
	}
}
