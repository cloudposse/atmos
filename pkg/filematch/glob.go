package filematch

import (
	"github.com/gobwas/glob"
)

// defaultGlobCompiler implements GlobCompiler using gobwas/glob.
type defaultGlobCompiler struct{}

func NewDefaultGlobCompiler() globCompiler {
	return &defaultGlobCompiler{}
}

// Compile expands brace patterns (e.g., *.{yml,yaml}) and compiles multiple glob patterns.
func (c *defaultGlobCompiler) Compile(pattern string) (compiledGlob, error) {
	expandedPatterns := c.expandBraces(pattern)

	var compiledGlobs []*glob.Pattern
	for _, p := range expandedPatterns {
		g, err := glob.Compile(p)
		if err != nil {
			return nil, err
		}
		compiledGlobs = append(compiledGlobs, g)
	}

	return &defaultGlob{compiledGlobs}, nil
}

// expandBraces expands patterns like "*.y{ml,aml}" into multiple patterns ["*.yml", "*.yaml"].
// Separate groups are combined, and nested groups are expanded in place.
// If no braces are found, it returns the original pattern in a slice.
func (c *defaultGlobCompiler) expandBraces(pattern string) []string {
	for start, char := range pattern {
		if char != '{' {
			continue
		}
		options, end := splitBraceGroup(pattern, start)
		if options == nil {
			continue
		}

		var expanded []string
		for _, opt := range options {
			expanded = append(expanded, c.expandBraces(pattern[:start]+opt+pattern[end:])...)
		}
		return expanded
	}

	return []string{pattern} // No braces found, return original pattern.
}

// splitBraceGroup splits the brace group opening at start on its top-level commas.
// It returns the options and the index just past the closing brace, or nil options
// if the group is empty or never closed.
func splitBraceGroup(pattern string, start int) (options []string, end int) {
	depth := 0
	optionStart := start + 1
	for i := start; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			depth++
		case ',':
			if depth == 1 {
				options = append(options, pattern[optionStart:i])
				optionStart = i + 1
			}
		case '}':
			depth--
			if depth > 0 {
				continue
			}
			if i == start+1 {
				return nil, 0
			}
			return append(options, pattern[optionStart:i]), i + 1
		}
	}
	return nil, 0
}

// defaultGlob now holds multiple compiled globs.
type defaultGlob struct {
	globs []*glob.Pattern
}

// Match checks if any compiled glob matches the input string.
func (g *defaultGlob) Match(s string) bool {
	for _, glob := range g.globs {
		if glob.Match(s) {
			return true
		}
	}
	return false
}
