package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
)

// supportsPolicyType is shared by discovery and strict manifest validation.
func supportsPolicyType(version, kind string) bool {
	return version == "atmos/v1" && kind == "Policy"
}

// discoverPolicyType reads only the discriminators. In particular, never
// unmarshal an unrelated document's spec into Go values or a Core schema.
func discoverPolicyType(data []byte) (bool, error) {
	var envelope struct {
		Version yaml.Node `yaml:"apiVersion"`
		Kind    yaml.Node `yaml:"kind"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&envelope); err != nil {
		return false, fmt.Errorf("%w: decode policy envelope: %w", errUtils.ErrPolicyInvalid, err)
	}
	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("%w: exactly one YAML document per file is required", errUtils.ErrPolicyInvalid)
	}
	if !validTypeField(&envelope.Version) || !validTypeField(&envelope.Kind) {
		return false, fmt.Errorf("%w: expected nonempty apiVersion and kind strings", errUtils.ErrPolicyInvalid)
	}
	group, version, grouped := strings.Cut(envelope.Version.Value, "/")
	if grouped && (group == "" || version == "" || strings.Contains(version, "/")) {
		return false, fmt.Errorf("%w: malformed apiVersion", errUtils.ErrPolicyInvalid)
	}
	return supportsPolicyType(envelope.Version.Value, envelope.Kind.Value), nil
}

func validTypeField(field *yaml.Node) bool {
	return field.Kind == yaml.ScalarNode && field.ShortTag() == "!!str" && field.Value != "" && strings.IndexFunc(field.Value, unicode.IsSpace) == -1
}
