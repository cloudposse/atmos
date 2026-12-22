package component

import (
	"fmt"
	"maps"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// ValidateComponentKinds checks declarations before inventory filters can hide an
// unknown kind. A registered kind need not implement any lifecycle operation.
func ValidateComponentKinds(stack string, components map[string]any, known []string) error {
	defer perf.Track(nil, "component.ValidateComponentKinds")()
	for _, kind := range slices.Sorted(maps.Keys(components)) {
		if !slices.Contains(known, kind) {
			return fmt.Errorf("%w: unknown component type %q in stack %q; register a provider or declare component.type on a custom command", errUtils.ErrInvalidComponent, kind, stack)
		}
	}
	return nil
}
