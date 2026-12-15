package value

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

// ItemErrors records the first failure hit while enumerating a mapping through Items, which
// cannot return an error itself. EvaluateValue surfaces it once the script returns.
type ItemErrors struct {
	err error
}

func (s *ItemErrors) record(err error) {
	if s != nil && s.err == nil {
		s.err = err
	}
}

func configurationValue(raw any, sink *ItemErrors) (starlark.Value, error) {
	switch value := raw.(type) {
	case nil:
		return starlark.None, nil
	case bool:
		return starlark.Bool(value), nil
	case string:
		return starlark.String(value), nil
	case int:
		return starlark.MakeInt(value), nil
	case int64:
		return starlark.MakeInt64(value), nil
	case uint64:
		return starlark.MakeUint64(value), nil
	case scalar.Number:
		return preservedNumber(value)
	case float64:
		return starlark.Float(value), nil
	default:
		return configurationInputCollection(raw, sink)
	}
}

const (
	decimalBase          = 10
	floatBits            = 64
	floatSignificandBits = 53
)

// preservedNumber converts only the value read by the script. Keep the original
// token in the configuration for JSON and HCL generation.
func preservedNumber(number scalar.Number) (starlark.Value, error) {
	text := string(number)
	if _, err := number.MarshalJSON(); err != nil || text == "" {
		return nil, fmt.Errorf("%w: invalid preserved number", errUtils.ErrStarlark)
	}
	if !strings.ContainsAny(text, ".eE") {
		integer, _ := new(big.Int).SetString(text, decimalBase)
		return starlark.MakeBigInt(integer), nil
	}

	return preservedDecimal(text)
}

func preservedDecimal(text string) (starlark.Value, error) {
	// Check the float range before expanding an exponent into a rational.
	f, err := strconv.ParseFloat(text, floatBits)
	if err != nil {
		return nil, fmt.Errorf("%w: preserved number exceeds the Starlark float range", errUtils.ErrStarlark)
	}
	if f == 0 {
		significand, _, _ := strings.Cut(strings.ToLower(text), "e")
		if strings.Trim(significand, "-0.") == "" {
			return starlark.Float(f), nil
		}
		return nil, fmt.Errorf("%w: preserved number would lose precision in Starlark", errUtils.ErrStarlark)
	}
	exact, ok := new(big.Rat).SetString(text)
	if ok {
		// HCL may emit a large integer in scientific notation.
		if exact.IsInt() && exact.Num().BitLen() > floatSignificandBits {
			return starlark.MakeBigInt(exact.Num()), nil
		}
		// Compare decimal values, allowing insignificant trailing zeros and
		// exponent spelling just as the producer allows ordinary float64 values.
		roundTrip, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, floatBits))
		if exact.Cmp(roundTrip) == 0 {
			return starlark.Float(f), nil
		}
	}
	return nil, fmt.Errorf("%w: preserved number would lose precision in Starlark", errUtils.ErrStarlark)
}

func configurationInputCollection(raw any, sink *ItemErrors) (starlark.Value, error) {
	switch value := raw.(type) {
	case ValueMap:
		return &configurationMap{values: value, sink: sink}, nil
	case map[string]any:
		return configurationValue(StaticMap(value), sink)
	case []any:
		values := make([]starlark.Value, len(value))
		for i, item := range value {
			converted, err := configurationValue(item, sink)
			if err != nil {
				return nil, err
			}
			values[i] = converted
		}
		list := starlark.NewList(values)
		list.Freeze()
		return list, nil
	default:
		return nil, fmt.Errorf("%w: unsupported configuration input %T", errUtils.ErrStarlark, raw)
	}
}

func configurationResult(value starlark.Value, visiting map[starlark.Value]bool) (any, error) {
	switch value := value.(type) {
	case starlark.NoneType:
		return nil, nil
	case starlark.Bool:
		return bool(value), nil
	case starlark.String:
		return string(value), nil
	case starlark.Int, starlark.Float:
		return configurationNumber(value)
	default:
		return configurationResultCollection(value, visiting)
	}
}

func configurationNumber(value starlark.Value) (any, error) {
	switch number := value.(type) {
	case starlark.Int:
		if n, ok := number.Int64(); ok {
			return n, nil
		}
		if n, ok := number.Uint64(); ok {
			return n, nil
		}
		return nil, fmt.Errorf("%w: integer result exceeds the int64 and uint64 ranges", errUtils.ErrStarlark)
	case starlark.Float:
		if !math.IsInf(float64(number), 0) && !math.IsNaN(float64(number)) {
			return float64(number), nil
		}
	}
	return nil, invalidConfigurationResult(value)
}

func configurationResultCollection(value starlark.Value, visiting map[starlark.Value]bool) (any, error) {
	switch value.(type) {
	case *starlark.List, *starlark.Dict, *configurationMap:
		if visiting[value] {
			return nil, fmt.Errorf("%w: cyclic return value", errUtils.ErrStarlark)
		}
		visiting[value] = true
		defer delete(visiting, value)
		return configurationCollection(value, visiting)
	default:
		return nil, invalidConfigurationResult(value)
	}
}

func invalidConfigurationResult(value starlark.Value) error {
	return fmt.Errorf("%w: expected null, bool, string, finite number, list, or string-keyed dictionary; got %s", errUtils.ErrStarlark, value.Type())
}

func configurationCollection(value starlark.Value, visiting map[starlark.Value]bool) (any, error) {
	if list, ok := value.(*starlark.List); ok {
		result := make([]any, list.Len())
		for i := range list.Len() {
			item, err := configurationResult(list.Index(i), visiting)
			if err != nil {
				return nil, err
			}
			result[i] = item
		}
		return result, nil
	}
	mapping := value.(starlark.Mapping)
	iter := value.(starlark.Iterable).Iterate()
	defer iter.Done()
	result := make(map[string]any)
	var key starlark.Value
	for iter.Next(&key) {
		name, ok := starlark.AsString(key)
		if !ok {
			return nil, fmt.Errorf("%w: dictionary keys must be strings", errUtils.ErrStarlark)
		}
		item, found, err := mapping.Get(key)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		result[name], err = configurationResult(item, visiting)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
