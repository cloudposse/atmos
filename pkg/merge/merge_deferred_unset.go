package merge

import (
	fntag "github.com/cloudposse/atmos/pkg/function/tag"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// RemovalMarker is implemented by a value that a YAML function processor returns to remove the map key or list
// item that holds it, such as the result of !unset.
type RemovalMarker interface {
	RemovesKey() bool
}

// isRemoval reports whether v removes the map key or list item that holds it: an !unset string, which the
// document pass deletes, or a processor's removal marker. Under explicit tags, only a tagged value is !unset.
func isRemoval(v any, strict bool) bool {
	if marker, ok := v.(RemovalMarker); ok {
		return marker.RemovesKey()
	}
	s, ok := v.(string)
	if !ok {
		return false
	}
	if _, tagged := yamlsource.Decode(s); strict && !tagged {
		return false
	}
	return fntag.MatchesTag(yamlsource.Expression(s), u.AtmosYamlFuncUnset)
}

// withoutRemovals returns a copy of value without the map keys and list items that hold a removal. A list whose
// items are all removed stays an empty list, as in the document pass.
func withoutRemovals(value any, strict bool) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			if !isRemoval(item, strict) {
				result[key] = withoutRemovals(item, strict)
			}
		}
		return result
	case []any:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			if !isRemoval(item, strict) {
				result = append(result, withoutRemovals(item, strict))
			}
		}
		return result
	}
	return value
}

// deleteValueAtPath removes the key at path. A missing parent leaves data unchanged.
func deleteValueAtPath(data map[string]any, path []string) {
	parent := data
	if len(path) > 1 {
		value, _ := GetValueAtPath(data, path[:len(path)-1])
		nested, ok := value.(map[string]any)
		if !ok {
			return
		}
		parent = nested
	}
	delete(parent, path[len(path)-1])
}
