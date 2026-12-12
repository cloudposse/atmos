package format

import (
	"fmt"

	atmosyaml "github.com/cloudposse/atmos/pkg/yaml"
)

// Format implements the Formatter interface for YAMLFormatter.
func (f *YAMLFormatter) Format(data map[string]interface{}, options FormatOptions) (string, error) {
	yamlBytes, err := atmosyaml.ConvertToYAMLWithFunctionExpressions(data)
	if err != nil {
		return "", fmt.Errorf("error formatting YAML output: %w", err)
	}
	return yamlBytes, nil
}
