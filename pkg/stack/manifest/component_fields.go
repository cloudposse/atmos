package manifest

import (
	"fmt"
	"strings"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// This is the only registered kind containing a slash. Keep stack and
// component names, and all custom kind identifiers, on the stricter grammar.
const cloudFormationKind = "aws/cloudformation"

type componentField struct {
	kind, name, expected string
	valid                func(any) bool
}

func nonemptyString(value any) bool {
	s, ok := value.(string)
	return ok && strings.TrimSpace(s) != ""
}

func dictionary(value any) bool {
	_, ok := value.(map[string]any)
	return ok
}

func listOf(valid func(any) bool) func(any) bool {
	return func(value any) bool {
		items, ok := value.([]any)
		for _, item := range items {
			if !valid(item) {
				return false
			}
		}
		return ok
	}
}

// Keep positional argument order stable. The same allowlist is used when
// materializing an effective component from multiple stack parents.
var componentFields = [...]componentField{
	{"helm", "chart", "a nonempty string", nonemptyString},
	{"helm", "values", "a dictionary", dictionary},
	{"kubernetes", "paths", "a list of paths", listOf(nonemptyString)},
	{"kubernetes", "manifests", "a list of objects or YAML strings", listOf(func(v any) bool { return dictionary(v) || nonemptyString(v) })},
	{"container", "image", "a nonempty string", nonemptyString},
	{"container", "build", "a dictionary", dictionary},
	{"emulator", "driver", "a nonempty string", nonemptyString},
	{cloudFormationKind, "path", "a nonempty string", nonemptyString},
	{cloudFormationKind, "stack_name", "a nonempty string", nonemptyString},
}

// IsComponentField reports whether a native runner field belongs to this kind.
func IsComponentField(kind, key string) bool {
	defer perf.Track(nil, "manifest.IsComponentField")()
	for _, field := range componentFields {
		if field.kind == kind && field.name == key {
			return true
		}
	}
	return false
}

type fieldArgs [len(componentFields)]starlark.Value

func (a *fieldArgs) parameters(common ...any) []any {
	for i, field := range componentFields {
		common = append(common, field.name+"?", &a[i])
	}
	return common
}

func (a *fieldArgs) capture(c *capture, path string) error {
	for i, raw := range a {
		if raw == nil {
			continue
		}
		field := componentFields[i]
		key := path + "." + field.name
		if field.kind != c.kind {
			return fmt.Errorf("%w: %s.%s requires kind %q", errUtils.ErrInvalidStackManifest, c.doc.Name, key, field.kind)
		}
		value, err := c.copy(key, raw, 0)
		if err != nil {
			return err
		}
		if !field.valid(value) {
			return fmt.Errorf("%w: %s.%s must be %s", errUtils.ErrInvalidStackManifest, c.doc.Name, key, field.expected)
		}
		c.component[field.name] = value
	}
	return nil
}
