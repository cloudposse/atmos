// Package export composes independently processed stack parents into one manifest.
package export

import (
	"fmt"
	"maps"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
)

type composition struct {
	groups map[string]any
	owners map[string]string
}

// Compose resolves each parent separately so stack defaults stay below
// inheritance and per-component list strategies apply before serialization.
func Compose(name string, parents map[string]map[string]any, resolve func(string, map[string]any) (map[string]any, error)) (manifest.Document, error) {
	defer perf.Track(nil, "export.Compose")()
	state := composition{groups: map[string]any{}, owners: map[string]string{}}
	for _, path := range slices.Sorted(maps.Keys(parents)) {
		parent := parents[path]
		if err := validateParent(path, parent); err != nil {
			return manifest.Document{}, err
		}
		// The custom component path adds template fields in place. Keep the
		// authored parent separate for validation and ownership checks.
		input, err := merge.DeepCopyMap(parent)
		if err != nil {
			return manifest.Document{}, err
		}
		resolved, err := resolve(path, input)
		if err != nil {
			return manifest.Document{}, err
		}
		if err := state.addParent(path, parent, resolved); err != nil {
			return manifest.Document{}, err
		}
	}
	return manifest.Document{Name: name, Config: map[string]any{"name": name, cfg.ComponentsSectionName: state.groups}}, nil
}

func validateParent(path string, parent map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(parent)) {
		switch key {
		case cfg.ComponentsSectionName, "import", "name", "vars", "settings":
		default:
			return fmt.Errorf("%w: %s: unsupported shared stack field %s", errUtils.ErrInvalidStackManifest, path, key)
		}
	}
	return nil
}

func (state composition) addParent(path string, parent, resolved map[string]any) error {
	kinds, _ := parent[cfg.ComponentsSectionName].(map[string]any)
	effective, _ := resolved[cfg.ComponentsSectionName].(map[string]any)
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		members, _ := kinds[kind].(map[string]any)
		values, _ := effective[kind].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(members)) {
			instance, _ := members[name].(map[string]any)
			processed, _ := values[name].(map[string]any)
			if err := state.addInstance(path, kind, name, instance, processed); err != nil {
				return err
			}
		}
	}
	return nil
}

func (state composition) addInstance(path, kind, name string, instance, processed map[string]any) error {
	id := kind + "/" + name
	if processed == nil {
		return fmt.Errorf("%w: %s: unable to export %s", errUtils.ErrInvalidStackManifest, path, id)
	}
	value, err := materialize(kind, instance, processed)
	if err != nil {
		return fmt.Errorf("%s: %s: %w", path, id, err)
	}
	group, ok := state.groups[kind].(map[string]any)
	if !ok {
		group = map[string]any{}
		state.groups[kind] = group
	}
	if previous, ok := group[name].(map[string]any); ok {
		if !component.ConfigsEqual([]map[string]any{previous, value}) {
			return fmt.Errorf("%w: conflicting %s in %s and %s", errUtils.ErrInvalidStackManifest, id, state.owners[id], path)
		}
		return nil
	}
	group[name], state.owners[id] = value, path
	return nil
}

// Emit effective values once. Reapplying inherits on reload would append
// lists a second time. Never silently omit an unsupported authored section.
func materialize(kind string, instance, processed map[string]any) (map[string]any, error) {
	for _, key := range slices.Sorted(maps.Keys(instance)) {
		switch key {
		case "vars", "settings", cfg.MetadataSectionName, "dependencies", cfg.ComponentSectionName, cfg.SourceSectionName, cfg.ProvisionSectionName:
		default:
			if !manifest.IsComponentField(kind, key) {
				return nil, fmt.Errorf("%w: unsupported shared component field %s", errUtils.ErrInvalidStackManifest, key)
			}
		}
	}
	value := map[string]any{}
	for _, key := range []string{"vars", "settings", "dependencies", cfg.SourceSectionName, cfg.ProvisionSectionName} {
		section, _ := processed[key].(map[string]any)
		if len(section) > 0 {
			value[key] = section
		}
	}
	preserveSource(value, instance, processed)
	for key, resolved := range processed {
		if manifest.IsComponentField(kind, key) {
			value[key] = resolved
		}
	}
	if metadata := effectiveMetadata(kind, processed); len(metadata) > 0 {
		value[cfg.MetadataSectionName] = metadata
	}
	return value, nil
}

// Some processors omit source and provision even when explicitly authored.
// An unrelated parent must not erase a pin or workdir.
func preserveSource(value, instance, processed map[string]any) {
	// Custom kinds retain URI shorthand instead of normalizing it to a map.
	if uri, ok := processed[cfg.SourceSectionName].(string); ok {
		value[cfg.SourceSectionName] = uri
	}
	for _, key := range []string{cfg.SourceSectionName, cfg.ProvisionSectionName} {
		if _, resolved := value[key]; resolved {
			continue
		}
		if authored, ok := instance[key]; ok {
			value[key] = authored
		}
	}
}

func effectiveMetadata(kind string, processed map[string]any) map[string]any {
	metadata, _ := processed[cfg.MetadataSectionName].(map[string]any)
	metadata = maps.Clone(metadata)
	delete(metadata, "inherits")
	// Legacy component also inherits configuration. Keep only its physical
	// implementation after materializing the inherited values.
	if impl, ok := processed[cfg.ComponentSectionName].(string); ok && impl != "" && cfg.IsBuiltinStackKind(kind) {
		if metadata == nil {
			metadata = map[string]any{}
		}
		metadata[cfg.ComponentSectionName] = impl
	}
	return metadata
}
