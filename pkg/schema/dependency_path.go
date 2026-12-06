package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// DependencyPath is either an authored path pattern or an exact filesystem path.
// The scalar form preserves existing manifest glob semantics.
type DependencyPath struct {
	Path    string
	Literal bool
}

// HasDependencyGlob reports whether a filesystem dependency needs glob matching.
func HasDependencyGlob(path string) bool {
	return strings.ContainsAny(filepath.ToSlash(path), `*?[]{}\`)
}

// ErrInvalidDependencyPath identifies malformed dependency path specifications.
var ErrInvalidDependencyPath = errors.New("expected a path string or an object containing a literal path")

func (p *DependencyPath) UnmarshalMapstructure(input any) error {
	switch v := input.(type) {
	case DependencyPath:
		*p = v
	case string:
		*p = DependencyPath{Path: v}
	case map[string]any:
		path, ok := v["literal"].(string)
		if len(v) != 1 || !ok || path == "" {
			return ErrInvalidDependencyPath
		}
		*p = DependencyPath{Path: path, Literal: true}
	default:
		return ErrInvalidDependencyPath
	}
	return nil
}

func (p *DependencyPath) UnmarshalYAML(node *yaml.Node) error {
	var v any
	if err := node.Decode(&v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDependencyPath, err)
	}
	return p.UnmarshalMapstructure(v)
}

func (p *DependencyPath) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDependencyPath, err)
	}
	return p.UnmarshalMapstructure(v)
}

func (p DependencyPath) value() any {
	if p.Literal {
		return map[string]string{"literal": p.Path}
	}
	return p.Path
}

func (p DependencyPath) MarshalYAML() (any, error) { return p.value(), nil }

func (p DependencyPath) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.value())
}
