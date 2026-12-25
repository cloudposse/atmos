package condition

import (
	"fmt"
	"slices"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
)

// partialResult is a condition result while some CEL variables have no value yet: true, false,
// unknown because it depends on those variables, or unknown and possibly an evaluation error that
// full evaluation reaches only for some of their values.
type partialResult int

const (
	partialFalse partialResult = iota
	partialTrue
	partialUnknown
	partialMayError
)

// MayHoldWithUnknownsE reports whether the condition can be true in ctx while the CEL variables
// named in unknown have no value yet, such as freshness facts before a step computes them. It
// returns true when the condition is true or its result depends on an unknown variable, and false
// only when the condition is false whatever those values turn out to be. For example, with
// checksum unknown and a success status, `status == "failure" && checksum.changed` is false, while
// `status == "failure" || checksum.changed` may hold. The implicit success gate applies as in
// EvaluateWithImplicitSuccessE. It returns an evaluation error only when full evaluation reaches
// the failing expression whatever the unknown values are, so the error is one EvaluateE returns too.
// An error that only some unknown values reach makes the result true: full evaluation decides.
//
//nolint:gocritic,lintroller // Public API keeps Context by value like EvaluateE; condition cannot import perf.
func (c Condition) MayHoldWithUnknownsE(ctx Context, unknown ...string) (bool, error) {
	if c.node == nil {
		return ctx.Status == PredicateSuccess, nil
	}
	if !c.MentionsLifecycleStatus() && ctx.Status != PredicateSuccess {
		return false, nil
	}
	result, err := c.node.evaluatePartial(ctx, unknown)
	return result != partialFalse, err
}

//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluatePartial(ctx Context, unknown []string) (partialResult, error) {
	switch n.Kind {
	case kindCEL:
		return n.evaluateCELPartial(ctx, unknown)
	case kindAll:
		return n.evaluateAllPartial(ctx, unknown)
	case kindAny:
		return n.evaluateAnyPartial(ctx, unknown)
	case kindNot:
		if len(n.Children) != 1 {
			return partialFalse, nil
		}
		result, err := n.Children[0].evaluatePartial(ctx, unknown)
		switch result {
		case partialTrue:
			return partialFalse, err
		case partialFalse:
			return partialTrue, err
		default:
			return result, err
		}
	default:
		// Predicates read only known context fields.
		ok, err := n.EvaluateE(ctx)
		return partialOf(ok), err
	}
}

//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluateAllPartial(ctx Context, unknown []string) (partialResult, error) {
	result := partialTrue
	for _, child := range n.Children {
		childResult, err := child.evaluatePartial(ctx, unknown)
		if err != nil {
			if result != partialTrue {
				// An earlier unknown branch can be false, so evaluation may never reach this one.
				return partialMayError, nil
			}
			return partialFalse, err
		}
		switch childResult {
		case partialFalse:
			if result == partialMayError {
				// Evaluation can fail on an earlier branch before it reaches this one.
				return partialMayError, nil
			}
			return partialFalse, nil
		case partialUnknown:
			if result == partialTrue {
				result = partialUnknown
			}
		case partialMayError:
			result = partialMayError
		}
	}
	return result, nil
}

//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluateAnyPartial(ctx Context, unknown []string) (partialResult, error) {
	result := partialFalse
	for _, child := range n.Children {
		childResult, err := child.evaluatePartial(ctx, unknown)
		if err != nil {
			if result != partialFalse {
				// An earlier unknown branch can be true, so evaluation may never reach this one.
				return partialMayError, nil
			}
			return partialFalse, err
		}
		switch childResult {
		case partialTrue:
			if result == partialMayError {
				// Evaluation can fail on an earlier branch before it reaches this one.
				return partialMayError, nil
			}
			return partialTrue, nil
		case partialUnknown:
			if result == partialFalse {
				result = partialUnknown
			}
		case partialMayError:
			result = partialMayError
		}
	}
	return result, nil
}

// evaluateCELPartial evaluates the CEL expression with the unknown variables marked as unknown.
// CEL's logical operators still short-circuit around them, so `false && unknown` is false.
//
//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluateCELPartial(ctx Context, unknown []string) (partialResult, error) {
	program, ast, err := n.partialProgram()
	if err != nil {
		return partialFalse, err
	}
	patterns := make([]*cel.AttributePatternType, 0, len(unknown))
	for _, name := range unknown {
		patterns = append(patterns, cel.AttributePattern(name))
	}
	vars, err := cel.PartialVars(ctx.activation(), patterns...)
	if err != nil {
		return partialFalse, fmt.Errorf("%w: failed to prepare CEL variables for %q: %w", ErrInvalidWhenCondition, n.Expr, err)
	}
	out, _, err := program.Eval(vars)
	if err != nil {
		return partialFalse, fmt.Errorf("%w: failed to evaluate CEL expression %q: %w", ErrInvalidWhenCondition, n.Expr, err)
	}
	if types.IsUnknown(out) {
		return n.unknownCELResult(ctx, unknown, ast), nil
	}
	result, ok := out.Value().(bool)
	if !ok {
		return partialFalse, fmt.Errorf("%w: CEL expression %q returned %T, expected bool", ErrInvalidWhenCondition, n.Expr, out.Value())
	}
	return partialOf(result), nil
}

// partialProgram builds the CEL program for partial evaluation and returns it with its checked AST.
//
//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) partialProgram() (cel.Program, *cel.Ast, error) {
	ast := n.celAst
	if ast == nil {
		var err error
		ast, err = compileCEL(n.Expr)
		if err != nil {
			return nil, nil, err
		}
	}
	env, err := conditionCELEnv()
	if err != nil {
		return nil, nil, err
	}
	program, err := env.Program(ast, cel.EvalOptions(cel.OptPartialEval))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: failed to create CEL program for %q: %w", ErrInvalidWhenCondition, n.Expr, err)
	}
	return program, ast, nil
}

// unknownCELResult classifies a CEL result that depends on unknown facts. Within one expression
// CEL turns `error && unknown` into unknown, so the result may hide an error. Boolean facts are
// probed with every value; an expression that references another unknown fact (sources,
// artifacts) anywhere, including a ternary branch evaluation never visited, cannot be probed
// exhaustively, so it may error.
//
//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) unknownCELResult(ctx Context, unknown []string, ast *cel.Ast) partialResult {
	for _, ref := range ast.NativeRep().ReferenceMap() {
		if _, ok := booleanFacts[ref.Name]; !ok && slices.Contains(unknown, ref.Name) {
			return partialMayError
		}
	}
	if n.celMayErrorWithFacts(ctx, unknown) {
		return partialMayError
	}
	return partialUnknown
}

// booleanFacts sets the boolean freshness facts a CEL expression can read, by identifier.
var booleanFacts = map[string]func(*Context, bool){
	"checksum":      func(c *Context, v bool) { c.ChecksumChanged = v },
	"timestamp":     func(c *Context, v bool) { c.TimestampChanged = v },
	"preconditions": func(c *Context, v bool) { c.PreconditionsSuccess = v },
}

// celMayErrorWithFacts reports whether the CEL expression fails for some values of the unknown
// boolean facts. Within one expression CEL turns `error && unknown` into unknown, so an error that
// only some fact values reach is found by evaluating every combination of those facts.
//
//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) celMayErrorWithFacts(ctx Context, unknown []string) bool {
	var setters []func(*Context, bool)
	for _, name := range unknown {
		if set, ok := booleanFacts[name]; ok {
			setters = append(setters, set)
		}
	}
	for mask := 0; mask < 1<<len(setters); mask++ {
		probe := ctx
		for i, set := range setters {
			set(&probe, mask&(1<<i) != 0)
		}
		if _, err := n.EvaluateE(probe); err != nil {
			return true
		}
	}
	return false
}

func partialOf(ok bool) partialResult {
	if ok {
		return partialTrue
	}
	return partialFalse
}
