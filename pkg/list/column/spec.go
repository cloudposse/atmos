package column

import (
	"regexp"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// fieldPathRe matches a field name or dotted field path, such as "stack" or "settings.depends_on".
var fieldPathRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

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
		if value == "" || (!strings.Contains(value, "{{") && fieldPathRe.MatchString(value)) {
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
