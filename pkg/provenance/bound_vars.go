package provenance

import (
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

type boundVarSource struct {
	baseItems      []baseListItem
	componentPaths []string
	stackStrategy  string
	appendDefault  []any
	stackVar       string
	paths          []string
	fallback       *m.ProvenanceEntry
}

// Build the lookup from the unfiltered component so the already-resolved base component
// chain remains available even when the user chooses the schema-only output.
func boundVarPaths(section map[string]any, config *schema.AtmosConfiguration, ctx *m.MergeContext) map[string]boundVarSource {
	settings, _ := section["settings"].(map[string]any)
	if !schema.ConfigurationOwned(settings) {
		return nil
	}
	component, _ := section["atmos_component"].(string)
	var bases []string
	_ = mapstructure.Decode(section["inheritance"], &bases)
	configuration, _ := settings["configuration"].(map[string]any)
	bindings, _ := configuration["stack_variable_inputs"].(map[string]any)
	stackStrategy := stackListStrategy(config)
	result := make(map[string]boundVarSource, len(bindings))
	for input, raw := range bindings {
		binding, _ := raw.(map[string]any)
		name, _ := binding["name"].(string)
		if name == "" {
			continue
		}
		prefix := "components.terraform." + component + "."
		paths := []string{
			prefix + "overrides.vars." + input, "terraform.overrides.vars." + input, "overrides.vars." + input,
			prefix + "vars." + input,
		}
		componentPaths := paths
		for _, base := range bases {
			paths = append(paths, "components.terraform."+base+".vars."+input)
		}
		paths = append(paths, "terraform.vars."+name, "vars."+name)
		source := boundVarSource{
			paths: paths, stackVar: name,
			componentPaths: componentPaths,
			stackStrategy:  stackStrategy,
		}
		if appendBoundLists(settings, config) {
			source.appendDefault, _ = binding["default"].([]any)
			source.baseItems = mergedBaseListItems(ctx, bases, input)
		}
		var loc struct {
			File string
			Line int
		}
		if err := mapstructure.Decode(binding["default_origin"], &loc); err == nil && loc.File != "" && loc.Line > 0 {
			source.fallback = &m.ProvenanceEntry{File: loc.File, Line: loc.Line, Type: m.ProvenanceTypeDefault}
		}
		result[input] = source
	}
	return result
}

// Paths include the index local to their author, even when the rendered index
// changes after a later append. Positional overlays can contribute map children.
type baseListItem struct {
	path     string
	overlays []string
}

func (item *baseListItem) entry(ctx *m.MergeContext, tail string) *m.ProvenanceEntry {
	if len(item.overlays) == 0 {
		return authoredEntry(ctx, item.path+tail)
	}
	paths := append([]string{item.path}, item.overlays...)
	return positionalOrigin(ctx, paths, tail)
}

// Follow the requested path using the native merge rules at each level.
// At list indices the destination wins unless both elements are maps.
// At map keys later fields win, with compatible containers merged recursively.
func positionalOrigin(ctx *m.MergeContext, paths []string, tail string) *m.ProvenanceEntry {
	indexed := true
	for {
		var origin *m.ProvenanceEntry
		paths, origin = positionalContributors(ctx, paths, indexed)
		if origin == nil || tail == "" {
			return origin
		}
		if len(paths) == 1 {
			return authoredEntry(ctx, paths[0]+tail)
		}
		indexed = tail[0] == '['
		end := strings.IndexAny(tail[1:], ".[") + 1
		if end == 0 {
			end = len(tail)
		}
		for i := range paths {
			paths[i] += tail[:end]
		}
		tail = tail[end:]
	}
}

// Filter the private path slice in place. When a field changes type, its old
// children no longer participate even if another layer later restores that type.
func positionalContributors(ctx *m.MergeContext, paths []string, indexed bool) ([]string, *m.ProvenanceEntry) {
	active := paths[:0]
	var origin *m.ProvenanceEntry
	for _, path := range paths {
		entry := authoredEntry(ctx, path)
		if entry == nil {
			continue
		}
		if indexed && origin != nil {
			if origin.ValueKind == reflect.Map && entry.ValueKind == reflect.Map {
				active = append(active, path)
			}
			continue
		}
		if origin != nil && !mergeableContainers(origin.ValueKind, entry.ValueKind) {
			active = active[:0]
		}
		active = append(active, path)
		origin = entry
	}
	return active, origin
}

func mergeableContainers(dst, src reflect.Kind) bool {
	return dst == src && (src == reflect.Map || src == reflect.Slice)
}

// Replay base list strategies in the same order that the stack processor
// accumulates inherited vars. The component and its overrides append afterward.
func mergedBaseListItems(ctx *m.MergeContext, bases []string, input string) []baseListItem {
	var items []baseListItem
	for _, base := range slices.Backward(bases) {
		prefix := "components.terraform." + base
		path := prefix + ".vars." + input
		list := authoredEntry(ctx, path)
		if list == nil {
			continue
		}
		strategy := authoredEntry(ctx, prefix+".settings.list_merge_strategy")
		items = mergeBaseListItems(items, path, list.ListLength, strategy)
	}
	return items
}

func mergeBaseListItems(items []baseListItem, path string, length int, strategy *m.ProvenanceEntry) []baseListItem {
	overlap := 0
	switch {
	case strategy.MatchesValue(m.ListMergeStrategyReplace):
		items = nil
	case strategy.MatchesValue(m.ListMergeStrategyMerge):
		overlap = min(len(items), length)
	}
	for i := range overlap {
		items[i].overlays = append(items[i].overlays, indexedPath(path, i, ""))
	}
	for i := overlap; i < length; i++ {
		items = append(items, baseListItem{path: indexedPath(path, i, "")})
	}
	return items
}

func stackListStrategy(config *schema.AtmosConfiguration) string {
	if config == nil {
		return m.ListMergeStrategyReplace
	}
	return config.Settings.ListMergeStrategy
}

func appendBoundLists(settings map[string]any, config *schema.AtmosConfiguration) bool {
	if strategy, _ := settings["list_merge_strategy"].(string); strategy != "" {
		return strategy == m.ListMergeStrategyAppend
	}
	return config != nil && config.Settings.ListMergeStrategy == m.ListMergeStrategyAppend
}

// Translate a rendered index back into the list that contributed the element.
// The binding prefix is followed by component values with their own indices.
func (src *boundVarSource) appendedIndex(ctx *m.MergeContext, suffix string) (*m.ProvenanceEntry, bool) {
	index, tail, ok := listIndex(suffix)
	if src.appendDefault == nil || !ok {
		return nil, false
	}
	for _, segment := range src.stackListSegments(ctx) {
		if index < segment.length {
			if segment.path == "" {
				return src.fallback, true
			}
			return segment.entry(ctx, index, tail), true
		}
		index -= segment.length
	}
	return src.componentListEntry(ctx, index, tail), true
}

// Paths are stored in lookup precedence order. Appending consumes the same
// layers in the opposite order, with index zero local to each layer.
func (src *boundVarSource) componentListEntry(ctx *m.MergeContext, index int, tail string) *m.ProvenanceEntry {
	if index < len(src.baseItems) {
		return src.baseItems[index].entry(ctx, tail)
	}
	index -= len(src.baseItems)
	for _, path := range slices.Backward(src.componentPaths) {
		parent := authoredEntry(ctx, path)
		if parent == nil {
			// A sparse context can have an element position without a list position.
			if entry := authoredEntry(ctx, indexedPath(path, index, tail)); entry != nil {
				return entry
			}
			continue
		}
		if index < parent.ListLength {
			return authoredEntry(ctx, indexedPath(path, index, tail))
		}
		index -= parent.ListLength
	}
	return nil
}

func listIndex(suffix string) (int, string, bool) {
	rest, ok := strings.CutPrefix(suffix, "[")
	if !ok {
		return 0, "", false
	}
	text, tail, found := strings.Cut(rest, "]")
	index, err := strconv.Atoi(text)
	return index, tail, found && err == nil && index >= 0
}

func indexedPath(path string, index int, tail string) string {
	return path + "[" + strconv.Itoa(index) + "]" + tail
}

type listSegment struct {
	mapOverlay string
	overlap    int
	path       string
	length     int
	offset     int
}

// Only overlapping maps merge their children. The enclosing element and
// non-map elements retain the destination's origin.
func (s *listSegment) entry(ctx *m.MergeContext, index int, tail string) *m.ProvenanceEntry {
	path := indexedPath(s.path, s.offset+index, "")
	if index < s.overlap {
		return positionalOrigin(ctx, []string{path, indexedPath(s.mapOverlay, index, "")}, tail)
	}
	return authoredEntry(ctx, path+tail)
}

// An explicit stack list, even an empty one, displaces the binding default.
func (src *boundVarSource) stackListSegments(ctx *m.MergeContext) []listSegment {
	globalPath := "vars." + src.stackVar
	terraformPath := "terraform." + globalPath
	global := authoredEntry(ctx, globalPath)
	terraform := authoredEntry(ctx, terraformPath)
	switch {
	case global == nil && terraform == nil:
		return []listSegment{{length: len(src.appendDefault)}}
	case terraform == nil:
		return []listSegment{{path: globalPath, length: global.ListLength}}
	case global != nil && src.stackStrategy == m.ListMergeStrategyAppend:
		return []listSegment{{path: globalPath, length: global.ListLength}, {path: terraformPath, length: terraform.ListLength}}
	case global != nil && src.stackStrategy == m.ListMergeStrategyMerge:
		// The native positional merge keeps overlapping scalars from the
		// destination and extends the list with any extra source elements.
		segments := []listSegment{{path: globalPath, length: global.ListLength, mapOverlay: terraformPath, overlap: min(global.ListLength, terraform.ListLength)}}
		if terraform.ListLength > global.ListLength {
			segments = append(segments, listSegment{path: terraformPath, offset: global.ListLength, length: terraform.ListLength - global.ListLength})
		}
		return segments
	default:
		return []listSegment{{path: terraformPath, length: terraform.ListLength}}
	}
}

func (lp *lineProvenanceContext) provenanceForPath(path string) *m.ProvenanceEntry {
	input, ok := strings.CutPrefix(path, "vars.")
	if !ok || len(lp.boundVars) == 0 {
		return findProvenance(lp.ctx, path)
	}
	end := strings.IndexAny(input, ".[")
	if end < 0 {
		end = len(input)
	}
	source, bound := lp.boundVars[input[:end]]
	if !bound {
		return findProvenance(lp.ctx, path)
	}
	if entry, handled := source.appendedIndex(lp.ctx, input[end:]); handled {
		return entry
	}
	for _, prefix := range source.paths {
		if entry := authoredEntry(lp.ctx, prefix+input[end:]); entry != nil {
			return entry
		}
	}
	return source.fallback
}

// Merged snapshots may pass a value through. Only an authored location identifies its source.
func authoredEntry(ctx *m.MergeContext, path string) *m.ProvenanceEntry {
	entries := ctx.GetProvenance(path)
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Line > 0 {
			return &entries[i]
		}
	}
	return nil
}
