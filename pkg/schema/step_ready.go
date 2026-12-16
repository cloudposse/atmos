package schema

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// readyKey is the YAML key of a background step's readiness check.
const readyKey = "ready"

// readyStreamFields are the keys a mapping-valued `ready:` accepts.
var readyStreamFields = []string{"stdout", "stderr", "output"}

// StepReady is the readiness check of a background shell step: the step is ready the first time
// its accumulated output matches. A string is one pattern matched against the combined output
// (stdout followed by stderr); a mapping has the command-output shape of `expect:` and lists
// patterns per stream (stdout, stderr, output). Patterns are regular expressions in multiline
// mode, so ^ and $ anchor at line boundaries, and may be written /like this/.
type StepReady struct {
	// Stdout lists patterns; the step's stdout must match at least one.
	Stdout []string `yaml:"stdout,omitempty" json:"stdout,omitempty" mapstructure:"stdout"`
	// Stderr lists patterns; the step's stderr must match at least one.
	Stderr []string `yaml:"stderr,omitempty" json:"stderr,omitempty" mapstructure:"stderr"`
	// Output lists patterns; stdout followed by stderr must match at least one.
	Output []string `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`
}

// Expect returns the readiness check as command-output criteria, or nil when r is nil.
func (r *StepReady) Expect() *Expect {
	if r == nil {
		return nil
	}
	return &Expect{Stdout: r.Stdout, Stderr: r.Stderr, Output: r.Output}
}

// UnmarshalYAML decodes a pattern string or a mapping of streams to patterns. A stream accepts a
// single pattern or a list. Any other key, such as the HTTP-only `status`, is rejected.
func (r *StepReady) UnmarshalYAML(node *yaml.Node) error {
	node = resolveYAMLAlias(node)
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag != "!!str" || strings.TrimSpace(node.Value) == "" {
			return readyShapeError()
		}
		*r = StepReady{Output: []string{node.Value}}
		return nil
	case yaml.MappingNode:
		return r.decodeMapping(node)
	default:
		return readyShapeError()
	}
}

func (r *StepReady) decodeMapping(node *yaml.Node) error {
	var decoded StepReady
	targets := map[string]*[]string{"stdout": &decoded.Stdout, "stderr": &decoded.Stderr, "output": &decoded.Output}
	// Reject a repeated stream before decoding it, so a later key cannot replace a criterion.
	pairs, err := flattenYAMLMapping(node, readyKey)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		key := pairs[i].Value
		target, ok := targets[key]
		if !ok {
			return fmt.Errorf("%w: `ready` does not support %q; use %s", ErrWorkflowControlStepInvalid, key, strings.Join(readyStreamFields, ", "))
		}
		if err := decodeStringOrSlice(pairs[i+1], target); err != nil {
			return fmt.Errorf("%w: `ready.%s` must be a pattern or a list of patterns", ErrWorkflowControlStepInvalid, key)
		}
	}
	if len(decoded.Stdout)+len(decoded.Stderr)+len(decoded.Output) == 0 {
		return fmt.Errorf("%w: `ready` must list at least one pattern", ErrWorkflowControlStepInvalid)
	}
	*r = decoded
	return nil
}

func readyShapeError() error {
	return fmt.Errorf("%w: `ready` must be a pattern string or a mapping of %s to patterns", ErrWorkflowControlStepInvalid, strings.Join(readyStreamFields, ", "))
}

// normalizeReadyValue returns m with a string-valued `ready` rewritten to its mapping form, so the
// mapstructure decode path accepts the same shorthand as UnmarshalYAML. A single-pattern stream is
// wrapped in a list for the same reason. The caller's map is never modified.
func normalizeReadyValue(m map[string]any) map[string]any {
	var normalized map[string]any
	switch ready := m[readyKey].(type) {
	case string:
		normalized = map[string]any{"output": []any{ready}}
	case map[string]any:
		normalized = make(map[string]any, len(ready))
		for key, value := range ready {
			if pattern, ok := value.(string); ok {
				value = []any{pattern}
			}
			normalized[key] = value
		}
	default:
		return m
	}
	copied := make(map[string]any, len(m))
	for key, value := range m {
		copied[key] = value
	}
	copied[readyKey] = normalized
	return copied
}
