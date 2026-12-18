package output

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	errUtils "github.com/cloudposse/atmos/errors"
)

// hclKeywordKeys are object keys that are valid identifiers but that HCL's expression parser treats specially at the
// start of an object constructor or as literal values (`{ for ... }` starts a for expression), so they are always
// quoted. Quoting them is harmless: a quoted key is always read as a literal string.
var hclKeywordKeys = map[string]bool{
	"for":   true,
	"in":    true,
	"if":    true,
	"null":  true,
	"true":  true,
	"false": true,
}

// quoteHCLString returns s as an HCL quoted string literal. It escapes using HCL's own rules rather than Go's: quotes,
// backslashes and control characters are escaped, and the template introducers `${` and `%{` are written as `$${` and
// `%%{`, so the value is never interpreted as an interpolation or directive when the file is loaded.
func quoteHCLString(s string) string {
	return string(hclwrite.TokensForValue(cty.StringVal(s)).Bytes())
}

// hclObjectKey returns key as written in an HCL object constructor. Keys that are valid HCL identifiers (and not
// keywords) are written bare, preserving the existing output. Any other key, such as one with spaces or slashes, a
// leading digit, an empty string or a keyword, is written as a quoted string so the generated file parses and keeps
// the key exactly.
func hclObjectKey(key string) string {
	if hclsyntax.ValidIdentifier(key) && !hclKeywordKeys[key] {
		return key
	}
	return quoteHCLString(key)
}

// validateHCLAttributeName reports an error when name cannot be written as a top-level HCL attribute name. Unlike
// object keys, top-level attribute names cannot be quoted, so a name that is not an HCL identifier would produce a file
// that does not parse. Terraform output names are always identifiers; an invalid name comes from --flatten folding a
// nested map key (for example `owner team`) into the top-level name.
func validateHCLAttributeName(name string) error {
	if hclsyntax.ValidIdentifier(name) {
		return nil
	}
	return errUtils.Build(fmt.Errorf("%w: %q", errUtils.ErrHCLInvalidAttributeName, name)).
		WithExplanationf("Cannot write %q as an HCL attribute name: HCL attribute names must be identifiers and cannot be quoted, so the generated file would not parse.", name).
		WithHint("With --flatten, nested map keys become part of the top-level name. Omit --flatten to keep nested maps as HCL objects, whose keys are quoted as needed.").
		WithHint("Use --format=json or --format=yaml to export keys that are not HCL identifiers.").
		WithContext("name", name).
		Err()
}

// formatHCL outputs as HCL format: key = "value".
func formatHCL(outputs map[string]any) (string, error) {
	keys := sortedKeys(outputs)
	var sb strings.Builder

	for _, key := range keys {
		value := outputs[key]
		if value == nil {
			continue // Skip null values.
		}
		if err := validateHCLAttributeName(key); err != nil {
			return "", err
		}

		hclValue, err := valueToHCL(value)
		if err != nil {
			return "", err
		}

		fmt.Fprintf(&sb, "%s = %s\n", key, hclValue)
	}

	return sb.String(), nil
}

// formatSingleHCL outputs a single value as HCL assignment.
func formatSingleHCL(key string, value any) (string, error) {
	if err := validateHCLAttributeName(key); err != nil {
		return "", err
	}
	hclValue, err := valueToHCL(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s = %s\n", key, hclValue), nil
}

// valueToHCL converts a terraform output value to HCL format.
func valueToHCL(value any) (string, error) {
	switch v := value.(type) {
	case string:
		// HCL escaping, not Go's %q: Go emits escapes HCL rejects (\a, \x00) and leaves ${ and %{ unescaped, which HCL
		// would evaluate as an interpolation or directive.
		return quoteHCLString(v), nil
	case float64:
		return formatHCLNumber(v), nil
	case bool:
		return fmt.Sprintf("%t", v), nil
	case nil:
		return "null", nil
	case []any:
		return formatHCLList(v)
	case map[string]any:
		return formatHCLObject(v)
	default:
		return formatHCLFallback(v)
	}
}

// formatHCLNumber formats a float64 as integer if whole, otherwise as float.
func formatHCLNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf(defaultFmt, v)
}

// formatHCLList formats a slice as an HCL list.
func formatHCLList(v []any) (string, error) {
	items := make([]string, 0, len(v))
	for _, item := range v {
		hclItem, err := valueToHCL(item)
		if err != nil {
			return "", err
		}
		items = append(items, hclItem)
	}
	return "[" + strings.Join(items, ", ") + "]", nil
}

// formatHCLObject formats a map as an HCL object.
func formatHCLObject(v map[string]any) (string, error) {
	keys := sortedKeys(v)
	items := make([]string, 0, len(keys))
	for _, key := range keys {
		hclValue, err := valueToHCL(v[key])
		if err != nil {
			return "", err
		}
		// Keys that are not HCL identifiers are quoted so the object parses and keeps the key exactly.
		items = append(items, fmt.Sprintf("%s = %s", hclObjectKey(key), hclValue))
	}
	return "{\n    " + strings.Join(items, "\n    ") + "\n  }", nil
}

// formatHCLFallback uses JSON encoding for unknown types.
func formatHCLFallback(v any) (string, error) {
	jsonBytes, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("failed to marshal value to HCL: %w", err)
	}
	return string(jsonBytes), nil
}
