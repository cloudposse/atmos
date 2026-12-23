package condition

import (
	"fmt"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
)

// partialResult is a three-valued condition result: true, false, or unknown because it depends
// on a CEL variable that has no value yet.
type partialResult int

const (
	partialFalse partialResult = iota
	partialTrue
	partialUnknown
)

// MayHoldWithUnknownsE reports whether the condition can be true in ctx while the CEL variables
// named in unknown have no value yet, such as freshness facts before a step computes them. It
// returns true when the condition is true or its result depends on an unknown variable, and false
// only when the condition is false whatever those values turn out to be. For example, with
// checksum unknown and a success status, `status == "failure" && checksum.changed` is false, while
// `status == "failure" || checksum.changed` may hold. The implicit success gate applies as in
// EvaluateWithImplicitSuccessE. It returns an evaluation error only when full evaluation reaches
// the failing expression whatever the unknown values are, so the error is one EvaluateE returns too.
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
			return partialUnknown, err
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
		if err != nil && result == partialUnknown {
			// An earlier unknown branch can be false, so evaluation may never reach this one.
			return partialUnknown, nil
		}
		if err != nil || childResult == partialFalse {
			return partialFalse, err
		}
		if childResult == partialUnknown {
			result = partialUnknown
		}
	}
	return result, nil
}

//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluateAnyPartial(ctx Context, unknown []string) (partialResult, error) {
	result := partialFalse
	for _, child := range n.Children {
		childResult, err := child.evaluatePartial(ctx, unknown)
		if err != nil && result == partialUnknown {
			// An earlier unknown branch can be true, so evaluation may never reach this one.
			return partialUnknown, nil
		}
		if err != nil {
			return partialFalse, err
		}
		if childResult == partialTrue {
			return partialTrue, nil
		}
		if childResult == partialUnknown {
			result = partialUnknown
		}
	}
	return result, nil
}

// evaluateCELPartial evaluates the CEL expression with the unknown variables marked as unknown.
// CEL's logical operators still short-circuit around them, so `false && unknown` is false.
//
//nolint:gocritic // Node methods keep value receivers for existing tests and aliases.
func (n Node) evaluateCELPartial(ctx Context, unknown []string) (partialResult, error) {
	ast := n.celAst
	if ast == nil {
		var err error
		ast, err = compileCEL(n.Expr)
		if err != nil {
			return partialFalse, err
		}
	}
	env, err := conditionCELEnv()
	if err != nil {
		return partialFalse, err
	}
	program, err := env.Program(ast, cel.EvalOptions(cel.OptPartialEval))
	if err != nil {
		return partialFalse, fmt.Errorf("%w: failed to create CEL program for %q: %w", ErrInvalidWhenCondition, n.Expr, err)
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
		return partialUnknown, nil
	}
	result, ok := out.Value().(bool)
	if !ok {
		return partialFalse, fmt.Errorf("%w: CEL expression %q returned %T, expected bool", ErrInvalidWhenCondition, n.Expr, out.Value())
	}
	return partialOf(result), nil
}

func partialOf(ok bool) partialResult {
	if ok {
		return partialTrue
	}
	return partialFalse
}
