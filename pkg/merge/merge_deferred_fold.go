package merge

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// mergeSlicesAppendStrategy folds all values in precedence order, as native merging does: consecutive lists are
// concatenated, maps deep-merge into maps, and any other value, or a container of the other type, replaces
// everything merged before it. A scalar function result above a list therefore replaces the list, and a list
// above that scalar replaces the scalar instead of appending to the list below it.
func mergeSlicesAppendStrategy(values []*DeferredValue) (interface{}, error) {
	return foldContainers(values, ListMergeStrategyAppend)
}

// mergeSliceItems merges two slice items, deep-merging if both are maps. The lists nested in the items
// combine according to the list merge strategy, as the stack merge combines them. As in native merging, an
// overlapping item that is not a map on both sides keeps the existing item.
func mergeSliceItems(dst, src interface{}, strategy string) (interface{}, error) {
	srcMap, srcIsMap := src.(map[string]interface{})
	dstMap, dstIsMap := dst.(map[string]interface{})

	if srcIsMap && dstIsMap {
		mergedMap := make(map[string]interface{}, len(dstMap))
		// Copy destination first.
		for k, v := range dstMap {
			mergedMap[k] = v
		}
		if err := mergeMapInto(mergedMap, srcMap, strategy); err != nil {
			return nil, fmt.Errorf("%w: merge slice items: %w", errUtils.ErrMerge, err)
		}
		return mergedMap, nil
	}

	// Keep the existing item if not both maps, as native merging does.
	return dst, nil
}

// mergeMapInto deep-merges a copy of src into dst, which the caller owns, with the rules of the native merge:
// maps merge into maps, the lists nested in them combine according to the list merge strategy (append appends,
// merge merges by index, any other strategy replaces), and any other value replaces. Unlike the native merge,
// a value that is neither a map nor a list is kept as is, so the opaque leaves a processor wraps concrete
// strings in survive the merge.
func mergeMapInto(dst, src map[string]interface{}, strategy string) error {
	for key, value := range src {
		current, exists := dst[key]
		if !exists {
			dst[key] = copyContainer(value)
			continue
		}
		merged, err := mergeContainerPair(current, value, strategy)
		if err != nil {
			return err
		}
		dst[key] = merged
	}
	return nil
}

// copyContainer returns a copy of a map or list with every nested map and list copied too, and any other
// value, including the opaque leaves a processor wraps concrete strings in, as is. Merging over a value that
// restarted a merge after a type change then never writes into the containers nested in the caller's input.
//
// An !append wrapper becomes a copy of its plain list, because no list is below it.
func copyContainer(value interface{}) interface{} {
	if list, isAppend := u.ExtractAppendListValue(value); isAppend {
		return copyContainer(list)
	}
	switch typed := value.(type) {
	case map[string]interface{}:
		copied := make(map[string]interface{}, len(typed))
		for k, v := range typed {
			copied[k] = copyContainer(v)
		}
		return copied
	case []interface{}:
		copied := make([]interface{}, len(typed))
		for i, v := range typed {
			copied[i] = copyContainer(v)
		}
		return copied
	}
	return value
}

// mergeSlicesMergeStrategy deep-merges slice items by index position. A value that is not a slice
// replaces everything merged before it, and later values merge over it according to their own type, so the
// highest-precedence value decides the result.
func mergeSlicesMergeStrategy(values []*DeferredValue) (interface{}, error) {
	if _, ok := values[0].Value.([]interface{}); !ok {
		return values[0].Value, nil
	}
	return foldContainers(values, ListMergeStrategyMerge)
}

// foldContainers merges values in precedence order. The merge operation follows the type of the value merged
// so far: maps deep-merge into maps, and lists combine according to the list merge strategy. Any other value,
// or a container of the other type, replaces everything merged before it, and the values after it then merge
// over that. The result is a copy: no input is modified, and the result shares no container with them.
func foldContainers(values []*DeferredValue, strategy string) (interface{}, error) {
	current := copyContainer(values[0].Value)
	for _, dv := range values[1:] {
		next, err := mergeContainerPair(current, dv.Value, strategy)
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

// mergeContainerPair merges value over current when both are maps or both are lists, and returns a copy of
// value otherwise. An !append wrapper adds its items to a list below it and replaces any other value with its
// plain list, as native merging resolves it.
func mergeContainerPair(current, value interface{}, strategy string) (interface{}, error) {
	if list, isAppend := u.ExtractAppendListValue(value); isAppend {
		return appendToList(current, list), nil
	}
	switch dst := current.(type) {
	case map[string]interface{}:
		if src, ok := value.(map[string]interface{}); ok {
			// Every container taken from the source is copied, so no container of the source is shared.
			if err := mergeMapInto(dst, src, strategy); err != nil {
				return nil, fmt.Errorf("%w: merge deferred maps: %w", errUtils.ErrMerge, err)
			}
			return dst, nil
		}
	case []interface{}:
		if src, ok := value.([]interface{}); ok {
			return mergeListPair(dst, src, strategy)
		}
	}
	return copyContainer(value), nil
}

// appendToList returns current followed by a copy of the items when current is a list, and a copy of the items
// otherwise. Current is owned by the fold, so it is extended in place.
func appendToList(current interface{}, items []interface{}) interface{} {
	copied, _ := copyContainer(items).([]interface{})
	if list, ok := current.([]interface{}); ok {
		return append(list, copied...)
	}
	return copied
}

// mergeListPair combines two lists according to the list merge strategy, from a copy of the source.
func mergeListPair(dst, src []interface{}, strategy string) (interface{}, error) {
	src, _ = copyContainer(src).([]interface{})
	switch strategy {
	case ListMergeStrategyMerge:
		return mergeListsByIndex(dst, src)
	case ListMergeStrategyAppend:
		return append(dst, src...), nil
	default:
		return src, nil
	}
}

// mergeListsByIndex deep-merges the items of src into dst by position and appends the items dst lacks.
func mergeListsByIndex(dst, src []interface{}) (interface{}, error) {
	for idx := 0; idx < len(src) && idx < len(dst); idx++ {
		merged, err := mergeSliceItems(dst[idx], src[idx], ListMergeStrategyMerge)
		if err != nil {
			return nil, err
		}
		dst[idx] = merged
	}
	if len(src) > len(dst) {
		dst = append(dst, src[len(dst):]...)
	}
	return dst, nil
}

// mergeSlices merges slice values according to the configured list merge strategy. Under every strategy the
// values fold in precedence order by type, so maps that follow a list still merge with each other; only
// consecutive lists combine according to the strategy.
func mergeSlices(values []*DeferredValue, strategy string) (interface{}, error) {
	if len(values) == 0 {
		return nil, nil
	}

	switch strategy {
	case ListMergeStrategyReplace:
		// Default: a later list replaces an earlier one, and any later value replaces a list.
		return foldContainers(values, ListMergeStrategyReplace)
	case ListMergeStrategyAppend:
		return mergeSlicesAppendStrategy(values)
	case ListMergeStrategyMerge:
		return mergeSlicesMergeStrategy(values)
	default:
		return nil, fmt.Errorf("%w: %s", errUtils.ErrUnknownListMergeStrategy, strategy)
	}
}

// mergeDeferredMaps deep-merges map values. A value that is not a map replaces everything merged before
// it, and later values merge over it according to their own type, so the highest-precedence value decides
// the result.
func mergeDeferredMaps(values []*DeferredValue, strategy string) (interface{}, error) {
	if _, ok := values[0].Value.(map[string]interface{}); !ok {
		return values[len(values)-1].Value, nil
	}
	return foldContainers(values, strategy)
}
