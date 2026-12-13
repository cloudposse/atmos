package provenance

import (
	"strings"

	"github.com/go-viper/mapstructure/v2"

	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

type boundVarSource struct {
	paths    []string
	fallback *m.ProvenanceEntry
}

// Build the lookup from the unfiltered component so the already-resolved base component
// chain remains available even when the user chooses the schema-only output.
func boundVarPaths(section map[string]any) map[string]boundVarSource {
	settings, _ := section["settings"].(map[string]any)
	if !schema.ConfigurationOwned(settings) {
		return nil
	}
	component, _ := section["atmos_component"].(string)
	var bases []string
	_ = mapstructure.Decode(section["inheritance"], &bases)
	configuration, _ := settings["configuration"].(map[string]any)
	bindings, _ := configuration["stack_variable_inputs"].(map[string]any)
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
		source := boundVarSource{paths: paths}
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
	for _, prefix := range source.paths {
		entries := lp.ctx.GetProvenance(prefix + input[end:])
		// Merged snapshots also appear in files which pass the value through.
		// Only a position in the file identifies an authored declaration.
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].Line > 0 {
				return &entries[i]
			}
		}
	}
	return source.fallback
}
