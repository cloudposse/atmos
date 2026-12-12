package stack

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// publicStackDocuments returns the public form of the stack config YAML documents.
// The document at index i is the YAML of the stack config stored under names[i] in stacks, so a document
// that needs a change is rendered again from that config's public form in publicStacks. A document
// rendered this way agrees exactly with its map entry, including which entry is kept when converted
// keys collide (Public chooses it while the source metadata is still available). Each document is
// paired with its own stack by name, never by content, and only when the stack's YAML is the
// document itself. Two files can share a name (a.yaml and a.yml); the map then holds only one of
// them, and the other file's document falls back to publicYAMLDocument, which still removes every
// transport but cannot agree with a map entry that belongs to the other file.
func publicStackDocuments(documents, names []string, stacks, publicStacks map[string]any) ([]string, error) {
	if documents == nil {
		return nil, nil
	}
	result := make([]string, len(documents))
	for i, document := range documents {
		public, err := publicYAMLDocument(document)
		if err != nil {
			return nil, err
		}
		if public != document && i < len(names) {
			if rendered, ok, err := renderPublicStack(document, names[i], stacks, publicStacks); err != nil {
				return nil, err
			} else if ok {
				public = rendered
			}
		}
		result[i] = public
	}
	return result, nil
}

// renderPublicStack renders the public YAML of the stack config stored under name when that
// config's YAML, as the stack processor writes it, is document. Unevaluated values render as
// the same tagged nodes the stack processor writes.
func renderPublicStack(document, name string, stacks, publicStacks map[string]any) (string, bool, error) {
	config, ok := stacks[name]
	if !ok {
		return "", false, nil
	}
	original, err := u.ConvertToYAML(config)
	if err != nil {
		return "", false, conversionError(err)
	}
	if original != document {
		return "", false, nil
	}
	public, err := u.ConvertToYAML(publicStacks[name])
	if err != nil {
		return "", false, conversionError(err)
	}
	return public, true, nil
}

// publicYAMLDocument removes the source transport from one stack config YAML document.
// Explicit YAML function tags (for example `!env "AWS_REGION"`) are kept; transported sources
// embedded in other text become readable (see yamlsource.PublicTags). A document that needs no
// change is returned unchanged.
func publicYAMLDocument(document string) (string, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(document), &node); err != nil {
		return "", conversionError(err)
	}
	if !yamlsource.PublicTags(&node) {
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

// publicStackConfigs applies yamlsource.PublicMap to every raw stack config.
func publicStackConfigs(configs map[string]map[string]any) map[string]map[string]any {
	if configs == nil {
		return nil
	}
	result := make(map[string]map[string]any, len(configs))
	for name, config := range configs {
		result[name] = yamlsource.PublicMap(config)
	}
	return result
}

// conversionError wraps a YAML parse or encode failure with the public conversion error.
func conversionError(err error) error {
	return fmt.Errorf("%w: %w", errUtils.ErrPublicYAMLConversion, err)
}
