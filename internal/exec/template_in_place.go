package exec

import (
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// inPlaceTemplates holds the templates of import-context values that the manifest pass runs itself, in
// document order. A placeholder scalar stands in for each one while the manifest is serialized and
// protected, and the output is quoted as a YAML string, so a value with an apostrophe or a line break
// cannot change the YAML around it. A nil value has no templates.
type inPlaceTemplates struct {
	marker string
	values []string
}

// add stores a template and returns the placeholder to serialize in its place.
func (p *inPlaceTemplates) add(value string) string {
	if p.marker == "" {
		p.marker = newTemplatePlaceholder("INPLACE")
	}
	p.values = append(p.values, value)
	return p.marker + "_" + strconv.Itoa(len(p.values)-1) + "_"
}

func (p *inPlaceTemplates) empty() bool {
	return p == nil || len(p.values) == 0
}

// insert replaces the placeholder scalars with their templates, between markers that quoteOutput finds.
func (p *inPlaceTemplates) insert(text string) string {
	if p.empty() {
		return text
	}
	// The placeholder starts with '*', so the encoder always writes it as a single-quoted scalar.
	scalar := regexp.MustCompile(`'` + regexp.QuoteMeta(p.marker) + `_(\d+)_'`)
	return scalar.ReplaceAllStringFunc(text, func(match string) string {
		index, err := strconv.Atoi(scalar.FindStringSubmatch(match)[1])
		if err != nil || index >= len(p.values) {
			return match
		}
		return p.marker + "<" + p.values[index] + p.marker + ">"
	})
}

// quoteOutput replaces the text between the markers of insert with a YAML string.
func (p *inPlaceTemplates) quoteOutput(text string) (string, error) {
	if p.empty() {
		return text, nil
	}
	marker := regexp.QuoteMeta(p.marker)
	output := regexp.MustCompile(`(?s)` + marker + `<(.*?)` + marker + `>`)
	var quoteErr error
	quoted := output.ReplaceAllStringFunc(text, func(match string) string {
		scalar, err := yaml.Marshal(&yaml.Node{
			Kind:  yaml.ScalarNode,
			Style: yaml.DoubleQuotedStyle,
			Value: output.FindStringSubmatch(match)[1],
		})
		if err != nil {
			quoteErr = err
		}
		return strings.TrimSuffix(string(scalar), "\n")
	})
	return quoted, quoteErr
}
