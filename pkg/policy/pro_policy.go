package policy

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var proPolicyVersion = regexp.MustCompile(`^pro\.atmos\.tools/v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$`)

// isProPolicy recognizes only an explicit, single Policy envelope. Leave the
// contents of spec to Pro. Anything ambiguous goes through strict Core decoding.
func isProPolicy(data []byte) bool {
	if !bytes.Contains(data, []byte("pro.atmos.tools/")) {
		return false
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if decoder.Decode(&doc) != nil || !errors.Is(decoder.Decode(new(yaml.Node)), io.EOF) {
		return false
	}
	return isProEnvelope(doc.Content[0])
}

func isProEnvelope(root *yaml.Node) bool {
	// apiVersion, kind, metadata and spec each have a key and a value.
	const envelopeNodes = 4 * 2
	if root.Kind != yaml.MappingNode || len(root.Content) != envelopeNodes {
		return false
	}
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].ShortTag() != "!!str" {
			return false
		}
	}
	var envelope map[string]any
	if root.Decode(&envelope) != nil {
		return false
	}
	version, _ := envelope["apiVersion"].(string)
	metadata, _ := envelope["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)
	spec, _ := envelope["spec"].(map[string]any)
	return proPolicyVersion.MatchString(version) && envelope["kind"] == "Policy" && strings.TrimSpace(name) != "" && len(spec) > 0
}
