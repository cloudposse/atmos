package render

import (
	"fmt"
	"math/big"
	"slices"
	"text/template"

	"github.com/hairyhenderson/gomplate/v5/conv"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Gomplate exposes its math namespace through an internal concrete type.
// Embed its public methods so templates keep the rest of the namespace.
type mathNamespace interface {
	IsInt(any) bool
	IsFloat(any) bool
	IsNum(any) bool
	Abs(any) (any, error)
	Add(...any) (any, error)
	Mul(...any) (any, error)
	Sub(any, any) (any, error)
	Div(any, any) (any, error)
	Rem(any, any) (any, error)
	Pow(any, any) (any, error)
	Seq(...any) ([]int64, error)
	Max(any, ...any) (any, error)
	Min(any, ...any) (any, error)
	Ceil(any) (any, error)
	Floor(any) (any, error)
	Round(any) (any, error)
}

type checkedMath struct{ mathNamespace }

func installCheckedMath(funcs template.FuncMap) {
	m := checkedMath{funcs["math"].(func() any)().(mathNamespace)}
	funcs["math"] = func() any { return m }
	funcs["add"], funcs["mul"], funcs["sub"] = m.Add, m.Mul, m.Sub
}

func (m checkedMath) Add(args ...any) (any, error) {
	defer perf.Track(nil, "render.checkedMath.Add")()
	return m.calculate(args, (*big.Int).Add, m.mathNamespace.Add)
}

func (m checkedMath) Mul(args ...any) (any, error) {
	defer perf.Track(nil, "render.checkedMath.Mul")()
	return m.calculate(args, (*big.Int).Mul, m.mathNamespace.Mul)
}

func (m checkedMath) Sub(a, b any) (any, error) {
	defer perf.Track(nil, "render.checkedMath.Sub")()
	return m.calculate([]any{a, b}, (*big.Int).Sub, func(args ...any) (any, error) { return m.mathNamespace.Sub(args[0], args[1]) })
}

// TemplateNumbers exposes large preserved integers as int64. Gomplate otherwise
// promotes them silently in mixed expressions and wraps integer overflow.
func (m checkedMath) calculate(args []any, op func(*big.Int, *big.Int, *big.Int) *big.Int, native func(...any) (any, error)) (any, error) {
	if !slices.ContainsFunc(args, func(v any) bool { _, ok := v.(int64); return ok }) {
		return native(args...)
	}
	if slices.ContainsFunc(args, m.IsFloat) {
		if err := checkFloatOperands(args); err != nil {
			return nil, err
		}
		return native(args...)
	}
	values, err := conv.ToInt64s(args...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrTemplateConversion, err)
	}
	result := big.NewInt(values[0])
	for _, v := range values[1:] {
		op(result, result, big.NewInt(v))
		if !result.IsInt64() {
			return nil, fmt.Errorf("%w: integer arithmetic overflow", errUtils.ErrTemplateEvaluation)
		}
	}
	return result.Int64(), nil
}

func checkFloatOperands(args []any) error {
	for _, arg := range args {
		if n, ok := arg.(int64); ok {
			if _, accuracy := big.NewInt(n).Float64(); accuracy != big.Exact {
				return fmt.Errorf("%w: integer would lose precision in floating-point arithmetic", errUtils.ErrTemplateConversion)
			}
		}
	}
	return nil
}
