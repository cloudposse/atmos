package stack

import (
	"bytes"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// plainYAMLDocuments rewrites each stack config YAML document so that explicit YAML function
// tags (for example `!env "AWS_REGION"`) become plain string scalars ('!env AWS_REGION').
// Documents without such tags are returned unchanged.
func plainYAMLDocuments(documents []string) ([]string, error) {
	if documents == nil {
		return nil, nil
	}
	result := make([]string, len(documents))
	for i, document := range documents {
		plain, err := plainYAMLDocument(document)
		if err != nil {
			return nil, err
		}
		result[i] = plain
	}
	return result, nil
}

func plainYAMLDocument(document string) (string, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(document), &node); err != nil {
		return "", err
	}
	if !hasFunctionTag(&node) {
		return document, nil
	}
	yamlsource.PlainTags(&node)
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(u.DefaultYAMLIndent)
	if err := encoder.Encode(&node); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// hasFunctionTag reports whether any node carries a local tag such as !env (not a core tag such as !!str).
func hasFunctionTag(node *yaml.Node) bool {
	if len(node.Tag) > 1 && node.Tag[0] == '!' && node.Tag[1] != '!' {
		return true
	}
	for _, child := range node.Content {
		if hasFunctionTag(child) {
			return true
		}
	}
	return false
}

// plainStackConfigs applies yamlsource.PlainMap to every raw stack config.
func plainStackConfigs(configs map[string]map[string]any) map[string]map[string]any {
	if configs == nil {
		return nil
	}
	result := make(map[string]map[string]any, len(configs))
	for name, config := range configs {
		result[name] = yamlsource.PlainMap(config)
	}
	return result
}
