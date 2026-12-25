package exec

import (
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/policy/guard"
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

// addSource stores the templates in the argument of a YAML function and returns the function with their
// placeholders. The encoder then writes its native tag, so the loader attributes it to this manifest.
func (p *inPlaceTemplates) addSource(source yamlsource.Source) string {
	var argument yaml.Node
	if !source.Sequence || yaml.Unmarshal([]byte(source.Argument), &argument) != nil {
		source.Argument = p.add(source.Argument)
		return source.Encode()
	}
	p.addScalars(&argument)
	encoded, err := yaml.Marshal(&argument)
	if err != nil {
		source.Argument = p.add(source.Argument)
		return source.Encode()
	}
	source.Argument = strings.TrimSpace(string(encoded))
	return source.Encode()
}

func (p *inPlaceTemplates) addScalars(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode {
		node.Value = p.add(node.Value)
	}
	for _, child := range node.Content {
		p.addScalars(child)
	}
}

// rememberSectionSources records the origin of the YAML functions in a processed section. Rendering an
// argument changes the value, so the origin the loader recorded for it no longer matches.
func rememberSectionSources(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for _, item := range typed {
			rememberSectionSources(item)
		}
	case []any:
		for _, item := range typed {
			rememberSectionSources(item)
		}
	case string:
		if source, ok := yamlsource.Decode(typed); ok && guard.ValueOrigin(typed).SourceFile == "" {
			guard.RememberValue(typed, guard.FileOrigin(source.File))
		}
	}
}

func (p *inPlaceTemplates) empty() bool {
	return p == nil || len(p.values) == 0
}

// insert replaces the placeholder scalars with their templates, between markers that quoteOutput finds.
func (p *inPlaceTemplates) insert(text string) string {
	if p.empty() {
		return text
	}
	// The placeholder starts with '*', so the encoder always quotes it: with double quotes after a tag.
	scalar := regexp.MustCompile(`['"]` + regexp.QuoteMeta(p.marker) + `_(\d+)_['"]`)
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
