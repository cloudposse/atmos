package render

import (
	"maps"
	"math/big"
	"slices"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

// TemplateNumbers adapts preserved numbers for Gomplate without mutating the input.
func TemplateNumbers(data any) any {
	defer perf.Track(nil, "render.TemplateNumbers")()
	result, _ := templateNumbers(data)
	return result
}

// Gomplate math accepts native numbers but rejects named strings. Copy only
// changed paths so rendering cannot replace the original JSON or HCL tokens.
// Leave unsupported numbers intact for display and serialization. Gomplate
// then rejects them if used in arithmetic instead of silently rounding them.
func templateNumbers(data any) (any, bool) {
	switch v := data.(type) {
	case scalar.Number:
		return templateNumber(v)
	case map[string]any:
		return templateNumberMap(v)
	case []any:
		return templateNumberList(v)
	}
	return data, false
}

func templateNumber(v scalar.Number) (any, bool) {
	n, err := v.ArithmeticValue()
	if err != nil {
		return v, false
	}
	if integer, ok := n.(*big.Int); ok {
		if !integer.IsInt64() {
			return v, false
		}
		return integer.Int64(), true
	}
	return n, true
}

func templateNumberMap(v map[string]any) (any, bool) {
	var out map[string]any
	for k, child := range v {
		if value, changed := templateNumbers(child); changed {
			if out == nil {
				out = maps.Clone(v)
			}
			out[k] = value
		}
	}
	if out != nil {
		return out, true
	}
	return v, false
}

func templateNumberList(v []any) (any, bool) {
	var out []any
	for i, child := range v {
		if value, changed := templateNumbers(child); changed {
			if out == nil {
				out = slices.Clone(v)
			}
			out[i] = value
		}
	}
	if out != nil {
		return out, true
	}
	return v, false
}
