package stack

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// plainYAMLDocuments rewrites each stack config YAML document so that explicit YAML function
// tags (for example `!env "AWS_REGION"`) become plain string scalars ('!env AWS_REGION'), and
// transported sources embedded in other text become readable. Documents that need no change
// are returned unchanged.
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
		return "", fmt.Errorf("%w: %w", errUtils.ErrPublicYAMLConversion, err)
	}
	if !yamlsource.PlainTags(&node) {
		return document, nil
	}
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(u.DefaultYAMLIndent)
	if err := encoder.Encode(&node); err != nil {
		return "", fmt.Errorf("%w: %w", errUtils.ErrPublicYAMLConversion, err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("%w: %w", errUtils.ErrPublicYAMLConversion, err)
	}
	return buf.String(), nil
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
