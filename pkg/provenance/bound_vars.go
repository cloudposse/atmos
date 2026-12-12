package provenance

import (
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The parent value hash distinguishes an authored empty list from a list
// whose elements have no recorded line numbers.
var emptyListHash = m.NewProvenanceEntry(m.ProvenanceEntryParams{Value: []any{}}).ValueHash

type boundVarSource struct {
	replaceStackLists bool
	appendDefault     []any
	stackVar          string
	paths             []string
	fallback          *m.ProvenanceEntry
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
	replaceLists := stackListsReplace(config)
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
			replaceStackLists: replaceLists,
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

func stackListsReplace(config *schema.AtmosConfiguration) bool {
	return config == nil || config.Settings.ListMergeStrategy == "" || config.Settings.ListMergeStrategy == m.ListMergeStrategyReplace
}

func appendBoundLists(settings map[string]any, config *schema.AtmosConfiguration) bool {
	if strategy, _ := settings["list_merge_strategy"].(string); strategy != "" {
		return strategy == m.ListMergeStrategyAppend
	}
	return config != nil && config.Settings.ListMergeStrategy == m.ListMergeStrategyAppend
}

// With append merging a component's index zero may appear after the whole
// default list. Only the default prefix has an unambiguous source offset.
func (src *boundVarSource) appendedIndex(ctx *m.MergeContext, suffix string) (*m.ProvenanceEntry, bool) {
	if src.appendDefault == nil || !strings.HasPrefix(suffix, "[") {
		return nil, false
	}
	indexText, _, ok := strings.Cut(suffix[1:], "]")
	index, err := strconv.Atoi(indexText)
	if !ok || err != nil || index < 0 {
		return nil, false
	}
	if path, authored := src.authoredListPath(ctx); authored {
		if path == "" {
			return nil, false
		}
		return authoredEntry(ctx, path+suffix), true
	}
	if len(src.appendDefault) == 0 {
		return nil, false
	}
	if index < len(src.appendDefault) {
		return src.fallback, true
	}
	return nil, true
}

// An authored empty list overrides the binding default, but contributes no
// elements. With replacement it also clears any lower-priority stack list.
func (src *boundVarSource) authoredListPath(ctx *m.MergeContext) (string, bool) {
	authored := false
	for _, prefix := range []string{"terraform.vars.", "vars."} {
		path := prefix + src.stackVar
		parent := authoredEntry(ctx, path)
		if parent == nil {
			continue
		}
		authored = true
		if parent.ValueHash != emptyListHash {
			return path, true
		}
		if src.replaceStackLists {
			return "", true
		}
	}
	return "", authored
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
