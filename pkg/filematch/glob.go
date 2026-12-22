package filematch

import (
	"regexp"
	"strings"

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

// bracePattern matches the innermost brace group in a glob pattern.
var bracePattern = regexp.MustCompile(`\{([^{}]+)\}`)

// expandBraces expands patterns like "*.y{ml,aml}" into multiple patterns ["*.yml", "*.yaml"]
// If no braces are found, it returns the original pattern in a slice.
func (c *defaultGlobCompiler) expandBraces(pattern string) []string {
	loc := bracePattern.FindStringSubmatchIndex(pattern)
	if loc == nil {
		return []string{pattern} // No braces found, return original pattern.
	}

	prefix := pattern[:loc[0]]
	suffix := pattern[loc[1]:]
	options := strings.Split(pattern[loc[2]:loc[3]], ",")
	var expanded []string

	for _, opt := range options {
		expanded = append(expanded, c.expandBraces(prefix+opt+suffix)...)
	}

	return expanded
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
