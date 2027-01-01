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
	apiVersion := policyTypeField(&envelope.Version)
	kind := policyTypeField(&envelope.Kind)
	if apiVersion == "" || kind == "" {
		return false, fmt.Errorf("%w: expected nonempty apiVersion and kind strings", errUtils.ErrPolicyInvalid)
	}
	group, version, grouped := strings.Cut(apiVersion, "/")
	if grouped && (group == "" || version == "" || strings.Contains(version, "/")) {
		return false, fmt.Errorf("%w: malformed apiVersion", errUtils.ErrPolicyInvalid)
	}
	return supportsPolicyType(apiVersion, kind), nil
}

// Resolve scalar aliases just as the strict string decoder does, without
// coercing numbers or booleans into type names.
func policyTypeField(field *yaml.Node) string {
	if field.Kind == yaml.AliasNode {
		field = field.Alias
	}
	if field.Kind != yaml.ScalarNode || field.ShortTag() != "!!str" || strings.IndexFunc(field.Value, unicode.IsSpace) != -1 {
		return ""
	}
	return field.Value
}
