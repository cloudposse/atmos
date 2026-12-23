package clean

import (
	"strings"

	"github.com/go-viper/mapstructure/v2"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// componentFolderEvaluationPaths requests only the fields that decide the component folder; the
// stack processor adds the other folder fields and the values they reference.
var componentFolderEvaluationPaths = [][]string{{"component"}}

// resolveTemplatedComponentFolder processes the stack again with the component folder fields
// rendered when `metadata.component` or `component` is a template, so clean targets the folder the
// component runs in. Rendering is limited to those fields and to templates that read no live data.
// The unrendered result is kept when rendering fails.
//
//nolint:gocritic // hugeParam: ConfigAndStacksInfo is passed by value like StackProcessor.ProcessStacks.
func (s *Service) resolveTemplatedComponentFolder(atmosConfig *schema.AtmosConfiguration, request, resolved schema.ConfigAndStacksInfo) schema.ConfigAndStacksInfo {
	if !componentFolderIsTemplated(atmosConfig, &resolved) {
		return resolved
	}
	request.StaticTemplatesOnly = true
	request.EvaluationPaths = componentFolderEvaluationPaths
	rendered, err := s.processor.ProcessStacks(atmosConfig, request)
	if err != nil {
		log.Debug("Cannot render the templated component folder for clean", "component", request.ComponentFromArg, "stack", request.Stack, "error", err)
		return resolved
	}
	return rendered
}

// componentFolderIsTemplated reports whether `metadata.component` or `component` contains the
// template opener the component renderer uses (the component's own delimiters, else `atmos.yaml`'s).
func componentFolderIsTemplated(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) bool {
	var settings schema.Settings
	if info.ComponentSettingsSection != nil {
		// Settings that cannot be decoded fall back to the project-wide delimiters.
		_ = mapstructure.Decode(info.ComponentSettingsSection, &settings)
	}
	opener := "{{"
	if pair := delimiters.ForComponent(atmosConfig, &settings); len(pair) == 2 && pair[0] != "" {
		opener = pair[0]
	}
	metadata, _ := info.ComponentSection["metadata"].(map[string]any)
	for _, value := range []any{metadata["component"], info.ComponentSection["component"]} {
		if text, ok := value.(string); ok && strings.Contains(text, opener) {
			return true
		}
	}
	return false
}
