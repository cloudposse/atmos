package scalar

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	yaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	decimalBase          = 10
	numberBits           = 64
	floatSignificandBits = 53
)

// Number retains a JSON decimal that a native integer or float cannot round-trip.
// Its explicit standard YAML tag preserves that decimal across stack template rendering.
type Number string

func (n Number) MarshalJSON() ([]byte, error) {
	defer perf.Track(nil, "scalar.Number.MarshalJSON")()
	if n == "" {
		return nil, fmt.Errorf("%w: empty number", errUtils.ErrInvalidFormat)
	}
	data, err := json.Marshal(json.Number(n))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidFormat, err)
	}
	return data, nil
}

func (n Number) yamlTag() string {
	if strings.ContainsAny(string(n), ".eE") {
		return floatTag
	}
	return "!!int"
}

func (n Number) MarshalYAML() (any, error) {
	defer perf.Track(nil, "scalar.Number.MarshalYAML")()
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: n.yamlTag(), Style: yaml.TaggedStyle, Value: string(n)}, nil
}

// NativeNumber keeps ordinary native types where re-encoding them yields the same number.
func NativeNumber(n json.Number) any {
	defer perf.Track(nil, "scalar.NativeNumber")()
	if i, err := n.Int64(); err == nil {
		return i
	}
	if u, err := strconv.ParseUint(n.String(), decimalBase, numberBits); err == nil {
		return u
	}
	if f, err := n.Float64(); err == nil && strconv.FormatFloat(f, 'g', -1, numberBits) == n.String() {
		return f
	}
	return Number(n)
}

// ArithmeticValue returns a *big.Int or a round-trippable float64 for expression
// evaluation. The original number remains available for serialization.
func (n Number) ArithmeticValue() (any, error) {
	defer perf.Track(nil, "scalar.Number.ArithmeticValue")()
	if _, err := n.MarshalJSON(); err != nil {
		return nil, fmt.Errorf("invalid preserved number: %w", err)
	}
	text := string(n)
	if !strings.ContainsAny(text, ".eE") {
		integer, _ := new(big.Int).SetString(text, decimalBase)
		return integer, nil
	}
	return preservedDecimal(text)
}

// Avoid counting insignificant fractional zeros against big.Rat's adjusted
// exponent limit. Keep the exponent and all significant digits unchanged.
func trimFractionZeros(text string) string {
	whole, fraction, found := strings.Cut(text, ".")
	if !found {
		return text
	}
	exponent := ""
	if i := strings.IndexAny(fraction, "eE"); i >= 0 {
		fraction, exponent = fraction[:i], fraction[i:]
	}
	fraction = strings.TrimRight(fraction, "0")
	if fraction == "" {
		return whole + exponent
	}
	return whole + "." + fraction + exponent
}

func preservedDecimal(text string) (any, error) {
	// Check the float range before expanding an exponent into a rational.
	f, err := strconv.ParseFloat(text, numberBits)
	if err != nil {
		return nil, fmt.Errorf("%w: preserved number exceeds the float range", errUtils.ErrInvalidFormat)
	}
	if f == 0 {
		significand, _, _ := strings.Cut(strings.ToLower(text), "e")
		if strings.Trim(significand, "-0.") == "" {
			return f, nil
		}
		return nil, fmt.Errorf("%w: preserved number would lose precision", errUtils.ErrInvalidFormat)
	}
	exact, ok := new(big.Rat).SetString(trimFractionZeros(text))
	if ok {
		// HCL may emit a large integer in scientific notation.
		if exact.IsInt() && exact.Num().BitLen() > floatSignificandBits {
			return exact.Num(), nil
		}
		// Compare decimal values, allowing insignificant trailing zeros and
		// exponent spelling just as the producer allows ordinary float64 values.
		roundTrip, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, numberBits))
		if exact.Cmp(roundTrip) == 0 {
			return f, nil
		}
	}
	return nil, fmt.Errorf("%w: preserved number would lose precision", errUtils.ErrInvalidFormat)
}
