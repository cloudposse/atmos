package stack

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// plainStackDocuments returns the public form of the stack config YAML documents. Each
// document is the YAML of one stack config in stacks, so a document that needs a change is
// rendered again from that config's public form in plainStacks: the documents and the maps
// then agree exactly, including which entry is kept when converted keys collide (Plain
// chooses it while the source metadata is still available). A document that matches no
// stack config falls back to plainYAMLDocument.
func plainStackDocuments(documents []string, stacks, plainStacks map[string]any) ([]string, error) {
	if documents == nil {
		return nil, nil
	}
	var rendered map[string]string
	result := make([]string, len(documents))
	for i, document := range documents {
		plain, err := plainYAMLDocument(document)
		if err != nil {
			return nil, err
		}
		if plain == document {
			result[i] = document
			continue
		}
		if rendered == nil {
			if rendered, err = renderPlainStacks(stacks, plainStacks); err != nil {
				return nil, err
			}
		}
		if fromMap, ok := rendered[document]; ok {
			plain = fromMap
		}
		result[i] = plain
	}
	return result, nil
}

// renderPlainStacks maps the YAML of each stack config, as the stack processor writes it, to
// the YAML of its public form.
func renderPlainStacks(stacks, plainStacks map[string]any) (map[string]string, error) {
	rendered := make(map[string]string, len(stacks))
	for name, config := range stacks {
		original, err := u.ConvertToYAML(config)
		if err != nil {
			return nil, conversionError(err)
		}
		plain, err := u.ConvertToYAML(plainStacks[name])
		if err != nil {
			return nil, conversionError(err)
		}
		rendered[original] = plain
	}
	return rendered, nil
}

// plainYAMLDocument rewrites one stack config YAML document so that explicit YAML function
// tags (for example `!env "AWS_REGION"`) become plain string scalars ('!env AWS_REGION'), and
// transported sources embedded in other text become readable. A document that needs no change
// is returned unchanged.
func plainYAMLDocument(document string) (string, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(document), &node); err != nil {
		return "", conversionError(err)
	}
	if !yamlsource.PlainTags(&node) {
		return document, nil
	}
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(u.DefaultYAMLIndent)
	if err := encoder.Encode(&node); err != nil {
		return "", conversionError(err)
	}
	if err := encoder.Close(); err != nil {
		return "", conversionError(err)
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

// conversionError wraps a YAML parse or encode failure with the public conversion error.
func conversionError(err error) error {
	return fmt.Errorf("%w: %w", errUtils.ErrPublicYAMLConversion, err)
}
