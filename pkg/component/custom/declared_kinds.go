package custom

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// RegisterDeclaredKinds registers every component kind declared by a custom
// command the same way running that command does, and returns the kind names in a stable order.
// A kind declared by several commands, such as deploy and destroy, registers once.
func RegisterDeclaredKinds(config *schema.AtmosConfiguration) ([]string, error) {
	defer perf.Track(config, "custom.RegisterDeclaredKinds")()

	declared := make(map[string]string)
	collectCustomComponentKinds(config.Commands, declared)
	kinds := make([]string, 0, len(declared))
	for kind := range declared {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		if err := EnsureRegistered(kind, customKindBasePath(config, kind, declared[kind])); err != nil {
			return nil, fmt.Errorf("registering component kind %q: %w", kind, err)
		}
	}
	return kinds, nil
}

// collectCustomComponentKinds walks the custom command tree and records each declared kind with
// the first non-empty component.base_path found for it.
func collectCustomComponentKinds(commands []schema.Command, declared map[string]string) {
	for i := range commands {
		c := &commands[i]
		if c.Component != nil && c.Component.Type != "" {
			if current, seen := declared[c.Component.Type]; !seen || current == "" {
				declared[c.Component.Type] = c.Component.BasePath
			}
		}
		collectCustomComponentKinds(c.Commands, declared)
	}
}

// customKindBasePath mirrors how custom commands register a kind: the command's own
// component.base_path, then the kind's plugin configuration, then components/<kind>.
func customKindBasePath(config *schema.AtmosConfiguration, kind, declared string) string {
	if declared != "" {
		return declared
	}
	if plugin, ok := config.Components.Plugins[kind].(map[string]any); ok {
		if path, ok := plugin["base_path"].(string); ok && path != "" {
			return path
		}
	}
	return filepath.ToSlash(filepath.Join("components", kind))
}
