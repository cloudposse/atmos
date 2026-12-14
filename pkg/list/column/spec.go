package column

import (
	"regexp"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// fieldPathRe matches a field name or dotted field path, such as "stack" or "settings.depends_on".
// Segments follow the Go template identifier rules: a Unicode letter or underscore, then letters, digits or underscores.
var fieldPathRe = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}_][\p{L}\p{N}_]*)*$`)

// ParseSpec parses a single `--columns` specification into a column config.
// Two forms are supported:
//   - Simple field name: "component" -> Name: "Component", Value: "{{ .component }}".
//   - Named column: "Name=template" -> Name: "Name", Value: "template". A value without
//     template syntax is treated as a field name, so "Name=stack" yields "{{ .stack }}".
//     A value that is not a field path, such as "manual-review", stays literal text.
//
// A named spec with an empty value ("Name=") renders the whole row context ("{{ . }}").
// It returns a zero Config for an empty spec and for a named spec with an empty name
// ("={{ .x }}"), which cannot produce a usable column.
func ParseSpec(spec string) Config {
	defer perf.Track(nil, "column.ParseSpec")()

	return parseSpec(spec, nil)
}

// parseSpec implements ParseSpec. When knownFields is non-nil, a bare value in a named spec is
// wrapped as a field reference only if its first path segment is in knownFields; otherwise it
// stays literal text.
func parseSpec(spec string, knownFields map[string]struct{}) Config {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return Config{}
	}

	// Check for Name=template format.
	if idx := strings.Index(spec, "="); idx >= 0 {
		name := strings.TrimSpace(spec[:idx])
		value := strings.TrimSpace(spec[idx+1:])
		if name == "" {
			return Config{}
		}

		// If the value is a bare field path (or empty), wrap it. Other text is kept as written.
		if value == "" || (!strings.Contains(value, "{{") && isFieldReference(value, knownFields)) {
			value = "{{ ." + value + " }}"
		}

		return Config{
			Name:  name,
			Value: value,
		}
	}

	// Simple field name: auto-generate template.
	// Use title case for display name.
	return Config{
		Name:  strings.Title(spec), //nolint:staticcheck // strings.Title is deprecated but works for simple ASCII column names.
		Value: "{{ ." + spec + " }}",
	}
}

// isFieldReference reports whether value is a field path that should be rendered as a field.
// With a nil knownFields every field path qualifies; otherwise its first segment must be known.
func isFieldReference(value string, knownFields map[string]struct{}) bool {
	if !fieldPathRe.MatchString(value) {
		return false
	}
	if knownFields == nil {
		return true
	}
	first, _, _ := strings.Cut(value, ".")
	_, ok := knownFields[first]

	return ok
}

// ParseSpecsForFields parses `--columns` specifications like ParseSpecs, but for a row type with a
// fixed set of fields. In a named spec, a bare word that is not one of the fields (or the first
// segment of a dotted path) stays literal text, so "Reason=manual" renders "manual" while
// "Where=stack" still renders the stack field. Simple field names and templates are unaffected.
func ParseSpecsForFields(specs, fields []string) []Config {
	defer perf.Track(nil, "column.ParseSpecsForFields")()

	known := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		known[f] = struct{}{}
	}

	var configs []Config
	for _, spec := range specs {
		if cfg := parseSpec(spec, known); cfg.Name != "" {
			configs = append(configs, cfg)
		}
	}

	return configs
}

// ParseSpecs parses `--columns` specifications with ParseSpec, dropping empty or invalid ones.
// It returns nil when no specification yields a column.
func ParseSpecs(specs []string) []Config {
	defer perf.Track(nil, "column.ParseSpecs")()

	var configs []Config
	for _, spec := range specs {
		if cfg := ParseSpec(spec); cfg.Name != "" {
			configs = append(configs, cfg)
		}
	}

	return configs
}
