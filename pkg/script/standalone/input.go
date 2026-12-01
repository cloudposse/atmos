// Package standalone holds the input handling shared by standalone scripts that declare their own
// command-line interface: value parsing, positional validation, help annotations, and usage errors.
package standalone

import (
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
)

const decimalBase = 10

// DecimalInt is a pflag.Value for integer flags. Unlike pflag's own integer flags it accepts only
// base-10 digits, so `010` is ten and `0x10` is rejected instead of being read as octal or hex.
type DecimalInt struct{ value int }

// NewDecimalInt creates a DecimalInt holding the flag's default value.
func NewDecimalInt(initial int) *DecimalInt {
	defer perf.Track(nil, "standalone.NewDecimalInt")()

	return &DecimalInt{value: initial}
}

// Set parses a base-10 integer.
func (v *DecimalInt) Set(raw string) error {
	defer perf.Track(nil, "standalone.DecimalInt.Set")()

	parsed, err := ParseDecimalInt(raw)
	if err != nil {
		return err
	}
	v.value = parsed
	return nil
}

// String returns the current value in decimal, which is the text pflag reads typed values from.
func (v *DecimalInt) String() string {
	defer perf.Track(nil, "standalone.DecimalInt.String")()

	return strconv.Itoa(v.value)
}

// Type names the flag type shown in help output.
func (v *DecimalInt) Type() string {
	defer perf.Track(nil, "standalone.DecimalInt.Type")()

	return "int"
}

// ValueError reports why a flag value was rejected. Its message is the bare reason: the callers
// that surface it add the flag name and, for environment values, the variable, so a sentinel
// prefix here would repeat in the output. It still satisfies errors.Is(err, ErrInvalidFlagValue).
type ValueError struct {
	Reason string
	Cause  error
}

// Error returns the reason alone.
func (e *ValueError) Error() string {
	defer perf.Track(nil, "standalone.ValueError.Error")()

	return e.Reason
}

// Unwrap exposes the underlying parse error, if any.
func (e *ValueError) Unwrap() error {
	defer perf.Track(nil, "standalone.ValueError.Unwrap")()

	return e.Cause
}

// Is makes every value error satisfy ErrInvalidFlagValue.
func (e *ValueError) Is(target error) bool {
	defer perf.Track(nil, "standalone.ValueError.Is")()

	return target == errUtils.ErrInvalidFlagValue
}

// ParseDecimalInt parses raw as a base-10 integer, for both command-line and environment values.
func ParseDecimalInt(raw string) (int, error) {
	defer perf.Track(nil, "standalone.ParseDecimalInt")()

	parsed, err := strconv.ParseInt(raw, decimalBase, strconv.IntSize)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, &ValueError{Reason: fmt.Sprintf("out of range for a %d-bit integer", strconv.IntSize), Cause: err}
		}
		return 0, &ValueError{Reason: "not a base-10 integer", Cause: err}
	}
	return int(parsed), nil
}

// ParseStringList splits a list value the way pflag's StringSlice does for command-line values:
// comma-separated, with CSV quoting for items that contain commas. An empty value is an empty list.
func ParseStringList(raw string) ([]string, error) {
	defer perf.Track(nil, "standalone.ParseStringList")()

	if raw == "" {
		return []string{}, nil
	}
	items, err := csv.NewReader(strings.NewReader(raw)).Read()
	if err != nil {
		return nil, &ValueError{Reason: err.Error(), Cause: err}
	}
	return items, nil
}

// ValidatePositionals checks the number of positional values against the declared arguments and
// names the first missing required argument.
func ValidatePositionals(specs []*flags.PositionalArgSpec, positional []string) error {
	defer perf.Track(nil, "standalone.ValidatePositionals")()

	for index, spec := range specs {
		if spec.Required && index >= len(positional) {
			return fmt.Errorf("%w: missing required argument `<%s>`", errUtils.ErrScriptUsage, spec.Name)
		}
		if index < len(positional) {
			if err := validatePositionalChoice(spec, positional[index]); err != nil {
				return err
			}
		}
	}
	if len(positional) <= len(specs) {
		return nil
	}
	extra := positional[len(specs)]
	if len(specs) == 0 {
		return fmt.Errorf("%w: unexpected argument %q, this script takes no positional arguments", errUtils.ErrScriptUsage, extra)
	}
	return fmt.Errorf("%w: unexpected argument %q, this script takes at most %d positional argument(s)", errUtils.ErrScriptUsage, extra, len(specs))
}

// validatePositionalChoice checks a supplied positional value against the argument's choices.
// An explicitly supplied empty value counts as a value too, so it is accepted only when the
// choices include it. Arguments without choices accept any value.
func validatePositionalChoice(spec *flags.PositionalArgSpec, value string) error {
	if len(spec.ValidValues) == 0 || slices.Contains(spec.ValidValues, value) {
		return nil
	}
	return fmt.Errorf("%w: invalid value %q for argument <%s> (valid values: %s)",
		errUtils.ErrInvalidFlagValue, value, spec.Name, strings.Join(spec.ValidValues, ", "))
}
