package provenance

import (
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

type boundVarSource struct {
	stackStrategy string
	appendDefault []any
	stackVar      string
	paths         []string
	fallback      *m.ProvenanceEntry
}

// Build the lookup from the unfiltered component so the already-resolved base component
// chain remains available even when the user chooses the schema-only output.
func boundVarPaths(section map[string]any, config *schema.AtmosConfiguration) map[string]boundVarSource {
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
		for _, base := range bases {
			paths = append(paths, "components.terraform."+base+".vars."+input)
		}
		paths = append(paths, "terraform.vars."+name, "vars."+name)
		source := boundVarSource{
			paths: paths, stackVar: name,
			stackStrategy: stackStrategy,
		}
		if appendBoundLists(settings, config) {
			source.appendDefault, _ = binding["default"].([]any)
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
			return authoredEntry(ctx, indexedPath(segment.path, segment.offset+index, tail)), true
		}
		index -= segment.length
	}
	// The last two lookup paths are the stack scopes already consumed above.
	for _, path := range src.paths[:len(src.paths)-2] {
		if entry := authoredEntry(ctx, indexedPath(path, index, tail)); entry != nil {
			return entry, true
		}
	}
	return nil, true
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
	path   string
	length int
	offset int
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
	case global != nil && src.stackStrategy == m.ListMergeStrategyMerge && global.ListLength > terraform.ListLength:
		// Positional merging retains the global tail at its original indices.
		return []listSegment{
			{path: terraformPath, length: terraform.ListLength},
			{path: globalPath, offset: terraform.ListLength, length: global.ListLength - terraform.ListLength},
		}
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
