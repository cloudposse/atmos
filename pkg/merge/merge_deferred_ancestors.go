package merge

import (
	"slices"
	"strings"
)

// ancestorReplacement classifies how higher layers replace an ancestor of a contribution's path.
type ancestorReplacement int

const (
	// ancestorKept means no higher layer replaces an ancestor with a value that is not a map.
	ancestorKept ancestorReplacement = iota
	// ancestorReplacedByFunction means only functions replace an ancestor, so whether the contribution
	// survives depends on whether their results are maps.
	ancestorReplacedByFunction
	// ancestorReplacedByValue means a concrete value that is not a map replaces an ancestor.
	ancestorReplacedByValue
)

// classifyAncestors reports how the layers above precedence replace an ancestor of path. A concrete value that
// is not a map, such as a scalar, a list or null, discards everything below it, as it does in ordinary merging.
// A function replaces the ancestor only when its result is not a map, which is known after evaluation.
func classifyAncestors(rawInputs []map[string]any, path []string, precedence int, strict bool) ancestorReplacement {
	result := ancestorKept
	for layer := precedence + 1; layer < len(rawInputs); layer++ {
		for end := 1; end < len(path); end++ {
			value, ok := GetValueAtPath(rawInputs[layer], path[:end])
			if !ok || isMap(value) {
				continue
			}
			if s, isString := value.(string); isString && isDeferredFunction(s, strict) {
				result = ancestorReplacedByFunction
				break
			}
			return ancestorReplacedByValue
		}
	}
	return result
}

// withAncestorFunctionResults applies the evaluated functions that replace an ancestor of a path to the
// contributions that they shadow. A function result that is not a map, or a function that was not evaluated,
// discards the contributions below it. A map result contributes its value at the path, at the function's own
// precedence, so a lower contribution merges under it as it would under a literal map. Paths without shadowed
// contributions are returned as is.
func withAncestorFunctionResults(dctx *DeferredMergeContext, values []*DeferredValue) []*DeferredValue {
	if !slices.ContainsFunc(values, func(dv *DeferredValue) bool { return dv.shadowed }) {
		return values
	}
	path := values[0].Path
	for end := 1; end < len(path) && len(values) > 0; end++ {
		for _, ancestor := range dctx.deferredValues[strings.Join(path[:end], ".")] {
			if ancestor.IsFunction || ancestor.evaluated {
				values = applyAncestorFunction(values, ancestor, path[end:])
			}
		}
	}
	return values
}

// applyAncestorFunction applies one ancestor function to the contributions below it. The result is a new slice.
func applyAncestorFunction(values []*DeferredValue, ancestor *DeferredValue, rest []string) []*DeferredValue {
	if !slices.ContainsFunc(values, func(dv *DeferredValue) bool { return dv.Precedence < ancestor.Precedence }) {
		return values
	}
	container, isMapResult := ancestor.Value.(map[string]any)
	if ancestor.IsFunction || !isMapResult {
		return slices.DeleteFunc(slices.Clone(values), func(dv *DeferredValue) bool { return dv.Precedence < ancestor.Precedence })
	}
	// The layer that holds the function at the ancestor holds nothing below it, so no contribution of the
	// path has the function's precedence.
	sub, ok := GetValueAtPath(container, rest)
	if !ok {
		return values
	}
	return append(slices.Clip(values), &DeferredValue{
		Path:       slices.Clone(values[0].Path),
		Value:      sub,
		Precedence: ancestor.Precedence,
		resolved:   true,
	})
}

// hasNavigableParent reports whether the parent of path is a map in data, so a value can be set at path. A
// shadowed path always has a parent, because only an ancestor can shadow it.
func hasNavigableParent(data map[string]any, path []string) bool {
	parent, ok := GetValueAtPath(data, path[:len(path)-1])
	return ok && isMap(parent)
}
